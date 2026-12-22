package state

import (
	"context"
	"errors"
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
	if _, _, err := s.AnswerOrder(ctx, other.ID, o.ID, `{"ok":true}`); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another runner answering = %v, want ErrNotFound", err)
	}
	first, fresh, err := s.AnswerOrder(ctx, laptop.ID, o.ID, `{"ok":true}`)
	if err != nil || !fresh || first.Answer != `{"ok":true}` || !first.Answered() {
		t.Fatalf("first answer = %+v, %v, %v", first, fresh, err)
	}
	again, fresh, err := s.AnswerOrder(ctx, laptop.ID, o.ID, `{"ok":false}`)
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
