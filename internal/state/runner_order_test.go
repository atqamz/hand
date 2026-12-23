package state

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
)

const runnerLogin = "iroh:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func runnerKinds(t *testing.T, s *Store, kinds ...string) []string {
	t.Helper()
	events, err := s.EventsAfter(context.Background(), 0, kinds, 100)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Kind + " " + e.Detail
	}
	return out
}

func TestAnOrderAnswerIsKeptAndASecondAnswerChangesNothing(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	laptop, err := s.AddRunner(ctx, "laptop", runnerLogin, hashA)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.AddRunner(ctx, "desk", runnerLogin, hashB)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ kind, body string }{{"rm -rf", "{}"}, {"ping", "[]"}, {"ping", "null"}, {"ping", "not json"}} {
		if _, err := s.EnqueueOrder(ctx, laptop.ID, c.kind, c.body); !errors.Is(err, ErrInvalid) {
			t.Fatalf("EnqueueOrder(%q, %q) = %v, want ErrInvalid", c.kind, c.body, err)
		}
	}
	if _, err := s.EnqueueOrder(ctx, 99, "ping", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("order for an unknown runner = %v, want ErrNotFound", err)
	}
	o, err := s.EnqueueOrder(ctx, laptop.ID, "ping", "")
	if err != nil || o.Body != "{}" || o.Answered() {
		t.Fatalf("EnqueueOrder = %+v, %v", o, err)
	}
	if open, err := s.OpenOrders(ctx, other.ID); err != nil || len(open) != 0 {
		t.Fatalf("another runner's open orders = %+v, %v", open, err)
	}
	if _, _, err := s.AnswerOrder(ctx, other.ID, o.ID, o.CreatedAt, `{"ok":true}`); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another runner answering = %v, want ErrNotFound", err)
	}
	for _, created := range []string{"", "2000-01-01T00:00:00Z"} {
		if _, _, err := s.AnswerOrder(ctx, laptop.ID, o.ID, created, `{"ok":true}`); !errors.Is(err, ErrNotFound) {
			t.Fatalf("an answer to the order given at %q = %v, want ErrNotFound", created, err)
		}
	}
	first, fresh, err := s.AnswerOrder(ctx, laptop.ID, o.ID, o.CreatedAt, `{"ok":true}`)
	if err != nil || !fresh || first.Answer != `{"ok":true}` || !first.Answered() {
		t.Fatalf("first answer = %+v, %v, %v", first, fresh, err)
	}
	again, fresh, err := s.AnswerOrder(ctx, laptop.ID, o.ID, o.CreatedAt, `{"ok":false}`)
	if err != nil || fresh || again != first {
		t.Fatalf("second answer = %+v, %v, %v; want the kept %+v", again, fresh, err, first)
	}
	if open, err := s.OpenOrders(ctx, laptop.ID); err != nil || len(open) != 0 {
		t.Fatalf("open after answer = %+v, %v", open, err)
	}
	want := []string{"runner.ordered 1 laptop o1 ping", "runner.answered 1 laptop o1 ping"}
	if got := runnerKinds(t, s, "runner.ordered", "runner.answered"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("events = %q, want %q", got, want)
	}
	if _, _, _, err := s.RemoveRunner(ctx, laptop.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Order(ctx, laptop.ID, o.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("order after its runner was removed = %v, want ErrNotFound", err)
	}
}

func TestARefusedOrderIsAnEventTheSupervisorWakesOn(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	laptop, err := s.AddRunner(ctx, "laptop", runnerLogin, hashA)
	if err != nil {
		t.Fatal(err)
	}
	const send = `{"attempt":7,"text":"deploy now to production"}`
	cases := []struct{ kind, body, answer, want string }{
		{"attempt.send", send, `{"error":"a7 is not at a prompt"}`, "order.failed a7: send o1 on runner laptop: a7 is not at a prompt"},
		{"attempt.stop", `{"attempt":7}`, `{"error":"the process did not stop"}`, "order.failed a7: stop o2 on runner laptop: the process did not stop"},
		{"attempt.clean", `{"attempt":7}`, `{"error":"the worktree is dirty"}`, "order.failed a7: clean o3 on runner laptop: the worktree is dirty"},
		{"attempt.send", send, `{"error":"unknown command \"deploy now to production\""}`, "order.failed a7: send o4 on runner laptop: the runner's reason quotes the message, so it is left out"},
		{"attempt.send", send, `{"output":"sent"}`, "runner.answered 1 laptop o5 attempt.send"},
		{"attempt.read", `{"attempt":7}`, `{"error":"no terminal"}`, "runner.answered 1 laptop o6 attempt.read"},
	}
	var want []string
	for _, c := range cases {
		o, err := s.EnqueueOrder(ctx, laptop.ID, c.kind, c.body)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.AnswerOrder(ctx, laptop.ID, o.ID, o.CreatedAt, c.answer); err != nil {
			t.Fatal(err)
		}
		want = append(want, c.want)
	}
	if got := runnerKinds(t, s, "order.failed", "runner.answered"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("events = %q, want %q", got, want)
	}
	if got := runnerKinds(t, s, WakeKinds...); len(got) != 4 {
		t.Fatalf("wake events = %q, want the four failures", got)
	}

	if _, err := s.db.Exec("CREATE TRIGGER crash BEFORE INSERT ON event WHEN NEW.kind = 'order.failed' BEGIN SELECT RAISE(ABORT, 'no event'); END"); err != nil {
		t.Fatal(err)
	}
	o, err := s.EnqueueOrder(ctx, laptop.ID, "attempt.stop", `{"attempt":7}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AnswerOrder(ctx, laptop.ID, o.ID, o.CreatedAt, `{"error":"the process did not stop"}`); err == nil {
		t.Fatal("an answer was kept without its event")
	}
	if got, err := s.Order(ctx, laptop.ID, o.ID); err != nil || got.Answered() {
		t.Fatalf("order after the failed event = %+v, %v; want it unanswered", got, err)
	}
}

func TestARunnerBatchMovesTheWatermarkOnceAndRefusesAGap(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	task := activeTask(t, s)
	r, err := s.AddRunner(ctx, "laptop", runnerLogin, hashA)
	if err != nil {
		t.Fatal(err)
	}
	spec := claudeSpec
	spec.TaskID, spec.RunnerID = task.ID, r.ID
	a, err := s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttemptRunning(ctx, a.ID, Terminal{PID: 1}); err != nil {
		t.Fatal(err)
	}
	batch := []RunnerItem{
		{Seq: 1, Kind: "event", Name: "attempt.started", Task: task.ID, Detail: "pane\nup"},
		{Seq: 2, Kind: "report", Attempt: a.ID, Status: ReportProgress, Body: "half way"},
		{Seq: 3, Kind: "event", Name: "Bad Name"},
	}
	res, err := s.ApplyRunnerBatch(ctx, r.ID, batch)
	if err != nil || res.Through != 3 || res.Kept != 3 || res.Applied != 2 || len(res.Rejected) != 1 || res.Rejected[0].Seq != 3 {
		t.Fatalf("first batch = %+v, %v", res, err)
	}
	reports := func() int {
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM report`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if reports() != 1 {
		t.Fatalf("reports after the first batch = %d, want 1", reports())
	}
	before := runnerKinds(t, s, "runner.event", "attempt.reported", "runner.rejected")
	if len(before) != 3 || before[0] != "runner.event 1 laptop attempt.started: pane up" {
		t.Fatalf("events = %q", before)
	}
	res, err = s.ApplyRunnerBatch(ctx, r.ID, batch)
	if err != nil || res.Through != 3 || res.Applied != 0 || len(res.Rejected) != 0 || reports() != 1 {
		t.Fatalf("resent batch = %+v, %v, reports %d", res, err, reports())
	}
	if got := runnerKinds(t, s, "runner.event", "attempt.reported", "runner.rejected"); len(got) != len(before) {
		t.Fatalf("a resent batch wrote events: %q", got)
	}
	res, err = s.ApplyRunnerBatch(ctx, r.ID, []RunnerItem{{Seq: 5, Kind: "event", Name: "late"}})
	if !errors.Is(err, ErrGap) || res.Through != 3 || res.Kept != 3 {
		t.Fatalf("gap batch = %+v, %v", res, err)
	}
	res, err = s.ApplyRunnerBatch(ctx, r.ID, []RunnerItem{{Seq: 3, Kind: "event", Name: "old"}, {Seq: 4, Kind: "event", Name: "next"}, {Seq: 6, Kind: "event", Name: "skip"}})
	if !errors.Is(err, ErrGap) || res.Through != 3 || res.Kept != 3 || res.Applied != 0 || len(res.Rejected) != 0 {
		t.Fatalf("gap inside a batch = %+v, %v", res, err)
	}
	if got, err := s.Runner(ctx, r.ID); err != nil || got.Through != 3 {
		t.Fatalf("watermark after a refused batch = %+v, %v", got, err)
	}
	res, err = s.ApplyRunnerBatch(ctx, r.ID, []RunnerItem{{Seq: 3, Kind: "event", Name: "old"}, {Seq: 4, Kind: "event", Name: "next"}})
	if err != nil || res.Through != 4 || res.Applied != 1 {
		t.Fatalf("overlapping batch = %+v, %v", res, err)
	}
	if got, err := s.Runner(ctx, r.ID); err != nil || got.Through != 4 {
		t.Fatalf("stored watermark = %+v, %v", got, err)
	}
}

func TestARunnerReportForAnAttemptThatIsNotItsOwnIsRejectedWithoutWritingAReport(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	task := activeTask(t, s)
	r, err := s.AddRunner(ctx, "laptop", runnerLogin, hashA)
	if err != nil {
		t.Fatal(err)
	}
	spec := claudeSpec
	spec.TaskID = task.ID
	local, err := s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttemptRunning(ctx, local.ID, Terminal{PID: 1}); err != nil {
		t.Fatal(err)
	}
	res, err := s.ApplyRunnerBatch(ctx, r.ID, []RunnerItem{{Seq: 1, Kind: "report", Attempt: local.ID, Status: ReportDone, Body: "forged"}, {Seq: 2, Kind: "report", Attempt: 99, Status: ReportDone, Body: "none"}, {Seq: 3, Kind: "nope"}})
	if err != nil || res.Through != 3 || res.Applied != 0 || len(res.Rejected) != 3 {
		t.Fatalf("batch = %+v, %v", res, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM report`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("reports = %d, %v; a rejected item writes none", n, err)
	}
	want := "runner.rejected 1 laptop #2 report a99: "
	if got := runnerKinds(t, s, "runner.rejected"); len(got) != 3 || !strings.HasPrefix(got[1], want) || len(got[1]) == len(want) {
		t.Fatalf("rejected events = %q; each names the attempt and the reason", got)
	}
	if _, err := s.EndAttempt(ctx, local.ID, AttemptStopped, "done"); err != nil {
		t.Fatal(err)
	}
	var order Order
	spec.RunnerID = r.ID
	spec.Started, spec.StartBody = &order, func(a Attempt) (string, error) { return `{"attempt":` + strconv.FormatInt(a.ID, 10) + `}`, nil }
	remote, err := s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := RunnerItem{Seq: 4, Kind: "report", Attempt: remote.ID, Status: ReportDone, Body: "old", StartCreatedAt: "2000-01-01T00:00:00Z"}
	none := RunnerItem{Seq: 5, Kind: "ended", Attempt: remote.ID, Status: AttemptFailed}
	mine := RunnerItem{Seq: 6, Kind: "running", Attempt: remote.ID, StartCreatedAt: order.CreatedAt}
	res, err = s.ApplyRunnerBatch(ctx, r.ID, []RunnerItem{old, none, mine})
	if err != nil || res.Kept != 6 || res.Applied != 1 || len(res.Rejected) != 2 {
		t.Fatalf("items of another start and of none = %+v, %v", res, err)
	}
	if a, err := s.Attempt(ctx, remote.ID); err != nil || a.Status != AttemptRunning {
		t.Fatalf("attempt = %+v, %v", a, err)
	}
	if _, err := s.ApplyRunnerBatch(ctx, r.ID, make([]RunnerItem, MaxRunnerBatch+1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversize batch = %v, want ErrInvalid", err)
	}
}

func TestARunnerSecretIsReadOnlyThroughTheRunnerKind(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	r, err := s.AddRunner(ctx, "laptop", runnerLogin, hashA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRunner(ctx, "desk", "", hashB); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a runner with no peer login = %v, want ErrInvalid", err)
	}
	got, login, ok, err := s.RunnerWithSecret(ctx, r.Device, hashA)
	if err != nil || !ok || got.ID != r.ID || login != runnerLogin {
		t.Fatalf("RunnerWithSecret = %+v, %q, %v, %v", got, login, ok, err)
	}
	if _, _, ok, _ := s.RunnerWithSecret(ctx, r.Device, hashB); ok {
		t.Fatal("a wrong secret read as the runner")
	}
	c, err := s.AddDevice(ctx, "Pixel", "iroh:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", hashA, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := s.RunnerWithSecret(ctx, c.ID, hashA); ok {
		t.Fatal("a Companion's secret read as a runner")
	}
	if _, ok, _ := s.DeviceWithSecret(ctx, r.Device, hashA); ok {
		t.Fatal("a runner's secret read as a Companion")
	}
}

func TestAReportThatArrivesWhileItsAttemptIsLaunchingIsKept(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	task := activeTask(t, s)
	r, err := s.AddRunner(ctx, "laptop", runnerLogin, hashA)
	if err != nil {
		t.Fatal(err)
	}
	spec := claudeSpec
	spec.TaskID, spec.RunnerID = task.ID, r.ID
	a, err := s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.ApplyRunnerBatch(ctx, r.ID, []RunnerItem{{Seq: 1, Kind: "report", Attempt: a.ID, Status: ReportDone, Body: "early"}, {Seq: 2, Kind: "running", Attempt: a.ID}})
	if err != nil || res.Applied != 2 || len(res.Rejected) != 0 {
		t.Fatalf("batch = %+v, %v", res, err)
	}
	reports, err := s.Reports(ctx, ReportFilter{}, 10)
	if err != nil || len(reports) != 1 || reports[0].AttemptID != a.ID {
		t.Fatalf("reports = %+v, %v", reports, err)
	}
	if got, err := s.Attempt(ctx, a.ID); err != nil || got.Status != AttemptRunning {
		t.Fatalf("attempt = %+v, %v", got, err)
	}
}
