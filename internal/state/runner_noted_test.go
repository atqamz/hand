package state

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type runnerWorker struct {
	s      *Store
	now    *time.Time
	r      Runner
	a      Attempt
	order  Order
	seq    int64
	kinds  []string
	before int64
}

func newRunnerWorker(t *testing.T) *runnerWorker {
	t.Helper()
	ctx := context.Background()
	s, now := alertStore(t)
	f := &runnerWorker{s: s, now: now, kinds: []string{"attempt.blocked", "attempt.working", "attempt.long", "attempt.keys", "attempt.sent", "attempt.turn_started", "attempt.unreadable", "attempt.checked", "attempt.limited", "attempt.quiet", "attempt.idle", "order.failed", "limit.reset"}}
	task := activeTask(t, s)
	var err error
	if f.r, err = s.AddRunner(ctx, "laptop", runnerLogin, hashA); err != nil {
		t.Fatal(err)
	}
	spec := claudeSpec
	spec.TaskID, spec.RunnerID = task.ID, f.r.ID
	spec.Started, spec.StartBody = &f.order, func(a Attempt) (string, error) { return `{"attempt":` + strconv.FormatInt(a.ID, 10) + `}`, nil }
	if f.a, err = s.AddAttempt(ctx, spec, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	f.apply(t, RunnerItem{Kind: "running"})
	if f.before, err = s.LastEventSeq(ctx); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *runnerWorker) apply(t *testing.T, items ...RunnerItem) BatchResult {
	t.Helper()
	for i := range items {
		f.seq++
		items[i].Seq = f.seq
		if items[i].Kind == "" {
			items[i].Kind = "noted"
		}
		if items[i].Attempt == 0 {
			items[i].Attempt = f.a.ID
		}
		if items[i].StartCreatedAt == "" {
			items[i].StartCreatedAt = f.order.CreatedAt
		}
	}
	res, err := f.s.ApplyRunnerBatch(context.Background(), f.r.ID, items)
	if err != nil || res.Through != f.seq {
		t.Fatalf("batch = %+v, %v", res, err)
	}
	return res
}

func (f *runnerWorker) wakes(t *testing.T) []string {
	t.Helper()
	events, err := f.s.WakeEventsAfter(context.Background(), f.before, WakeKinds, 100)
	if err != nil {
		t.Fatal(err)
	}
	return noteLines(slices.DeleteFunc(events, func(e Event) bool { return !e.Wakes() || strings.HasPrefix(e.Kind, "runner.") }))
}

func noteLines(events []Event) []string {
	out := []string{}
	for _, e := range events {
		out = append(out, strings.TrimSpace(e.Kind+" "+e.Detail+" "+e.Rule))
	}
	return out
}

func TestAFactAboutARunnersWorkerIsTheEventTheHostWritesItself(t *testing.T) {
	const reset = "2026-10-27T03:04:05Z"
	for _, c := range []struct {
		name     string
		items    []RunnerItem
		rejected int
		want     []string
		wakes    int
	}{
		{"blocked", []RunnerItem{{Name: "blocked", Detail: "Do you want\nto proceed?"}}, 0, []string{"attempt.blocked a1: Do you want to proceed?"}, 1},
		{"blocked and answered", []RunnerItem{{Name: "blocked", Detail: "Proceed?"}, {Name: "working", Detail: "forged"}}, 0, []string{"attempt.blocked a1: Proceed?", "attempt.working a1:"}, 0},
		{"first turn and long turn", []RunnerItem{{Name: "turn_started"}, {Name: "long", Detail: "working for 2h"}}, 0, []string{"attempt.turn_started a1:", "attempt.long a1: working for 2h"}, 0},
		{"unreadable and back", []RunnerItem{{Name: "unreadable", Detail: "no answer"}, {Name: "checked", Detail: "answers again"}}, 0, []string{"attempt.unreadable a1: no answer", "attempt.checked a1: answers again"}, 1},
		{"silent, reminded, silent again", []RunnerItem{{Name: "quiet", Status: RuleReminded}, {Name: "sent", Detail: "reminder, 90 bytes"}, {Name: "working"}, {Name: "quiet"}}, 0, []string{
			"attempt.quiet a1: turn ended without a new report; Hand reminds it reminded", "attempt.sent a1: reminder, 90 bytes", "attempt.working a1:", "attempt.quiet a1: turn ended without a new report unsure"}, 1},
		{"a reminder that did not arrive", []RunnerItem{{Name: "unsent", Detail: "pane gone"}}, 0, []string{"order.failed a1: send reminder: pane gone"}, 1},
		{"api error", []RunnerItem{{Name: "quiet", Detail: "overloaded"}}, 0, []string{"attempt.quiet a1: api error: overloaded"}, 1},
		{"limited and reset", []RunnerItem{{Name: "limited", Detail: "You've hit your limit (~2001-01-01T00:00:00Z)", Until: reset}, {Name: "reset", Until: reset, Status: "continues"}}, 0, []string{
			"attempt.limited a1: You've hit your limit (~" + reset + ")", "limit.reset claude on runner laptop reset at " + reset + ": waiting a1 (continues by itself)"}, 2},
		{"a reset after the worker went on", []RunnerItem{{Name: "limited", Detail: "limit", Until: reset}, {Name: "working"}, {Name: "reset", Until: reset}}, 0, []string{"attempt.limited a1: limit (~" + reset + ")", "attempt.working a1:"}, 1},
		{"an attempt that ended", []RunnerItem{{Kind: "ended", Status: AttemptStopped, Detail: "stopped"}, {Name: "blocked", Detail: "late"}, {Name: "quiet"}, {Name: "limited", Detail: "limit", Until: reset}, {Name: "reset", Until: reset}, {Name: "unsent", Detail: "late"}}, 0, []string{}, 0},
		{"another start of the attempt", []RunnerItem{{Name: "blocked", Detail: "old", StartCreatedAt: "2000-01-01T00:00:00Z"}}, 1, []string{}, 0},
		{"an attempt nobody made", []RunnerItem{{Name: "blocked", Detail: "x", Attempt: 99}}, 1, []string{}, 0},
		{"values that are not allowed", []RunnerItem{{Name: "reported", Detail: "r1 done"}, {Name: ""}, {Name: "sent", Detail: "rm -rf"}, {Name: "limited", Detail: "limit", Until: "tomorrow"}, {Name: "reset"}}, 5, []string{}, 0},
		{"a reset no limit has", []RunnerItem{{Name: "limited", Detail: "limit (~9999-12-31T23:59:59Z)", Until: "9999-12-31T23:59:59Z"}, {Name: "limited", Detail: "limit", Until: "2026-11-11T00:00:00Z"}, {Name: "limited", Detail: "(~9999-12-31T23:59:59Z)", Until: "9999-12-31T23:59:59Z"}, {Name: "limited", Detail: "(~9999-12-31T23:59:59Z)"}, {Name: "reset", Until: "9999-12-31T23:59:59Z"}}, 1, []string{"attempt.limited a1: limit", "attempt.limited a1: limit", "attempt.limited a1:", "attempt.limited a1:"}, 4},
		{"a detail that is too long", []RunnerItem{{Name: "blocked", Detail: strings.Repeat("é", 2*maxItemDetail)}}, 0, []string{"attempt.blocked a1: " + strings.Repeat("é", maxItemDetail)}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newRunnerWorker(t)
			res := f.apply(t, c.items...)
			if len(res.Rejected) != c.rejected {
				t.Fatalf("rejected = %+v, want %d", res.Rejected, c.rejected)
			}
			events, err := f.s.EventsAfter(context.Background(), f.before, f.kinds, 100)
			if err != nil {
				t.Fatal(err)
			}
			if got := noteLines(events); !slices.Equal(got, c.want) {
				t.Fatalf("events =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
			if wakes := f.wakes(t); len(wakes) != c.wakes {
				t.Fatalf("wakes = %q, want %d", wakes, c.wakes)
			}
		})
	}

	f := newRunnerWorker(t)
	other, err := f.s.AddRunner(context.Background(), "desk", runnerLogin, hashB)
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.s.ApplyRunnerBatch(context.Background(), other.ID, []RunnerItem{{Seq: 1, Kind: "noted", Name: "blocked", Attempt: f.a.ID, StartCreatedAt: f.order.CreatedAt}})
	if err != nil || len(res.Rejected) != 1 {
		t.Fatalf("another runner's fact = %+v, %v", res, err)
	}
}

func TestEachNoteOfARunnersWatcherReachesTheHostOnce(t *testing.T) {
	ctx := context.Background()
	host := newRunnerWorker(t)
	now := fixed
	cache, err := Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	reset := fixed.Add(time.Hour).UTC().Truncate(time.Second)
	spec := claudeSpec
	spec.ID, spec.TaskID = host.a.ID, 3
	turnEnd := func(apiError string, remind bool) func() error {
		return func() error { _, _, _, err := cache.RecordTurnEnd(ctx, spec.ID, apiError, remind); return err }
	}
	note := func(kind, detail string) func() error {
		return func() error { return cache.NoteAttempt(ctx, spec.ID, kind, detail) }
	}
	var started int64
	for i, step := range []func() error{
		func() error { return cache.InitCache(ctx, "f0000000000aa", "hand") },
		func() error { return cache.PutProject(ctx, "app", t.TempDir(), "x") },
		func() error { return cache.PutTask(ctx, Task{ID: 3, Project: "app", Title: "Fix it"}) },
		func() error { _, err := cache.ClaimStart(ctx, spec.ID, host.order.CreatedAt); return err },
		func() error { _, err := cache.AddAttempt(ctx, spec, t.TempDir()); return err },
		func() error { _, err := cache.AttemptRunning(ctx, spec.ID, Terminal{PID: 1}); return err },
		func() (err error) { started, err = cache.LastEventSeq(ctx); return err },
		note("turn_started", ""),
		note("blocked", "Proceed?"),
		note("working", ""),
		note("context", "80% used"),
		turnEnd("", true),
		func() error { return cache.EndReminder(ctx, spec.ID, 90, "") },
		note("working", ""),
		turnEnd("", true),
		note("working", ""),
		func() error {
			return cache.NoteAttemptLimited(ctx, spec.ID, "You've hit your limit (~"+reset.Format(time.RFC3339)+")", "", reset)
		},
		func() error {
			now = reset.Add(time.Minute)
			_, err := cache.FireLimitResets(ctx, func(string) bool { return true })
			return err
		},
		note("working", ""),
		turnEnd("overloaded", true),
	} {
		if err := step(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	items, err := cache.Outbox(ctx)
	if err != nil {
		t.Fatal(err)
	}
	host.before = 0
	for _, batch := range [][]RunnerItem{items[1:3], items[1:5], items[3:], items} {
		if res, err := host.s.ApplyRunnerBatch(ctx, host.r.ID, batch); err != nil || len(res.Rejected) != 0 {
			t.Fatalf("batch = %+v, %v", res, err)
		}
	}
	lines := func(s *Store, after int64) []string {
		events, err := s.EventsAfter(ctx, after, host.kinds, 100)
		if err != nil {
			t.Fatal(err)
		}
		return noteLines(events)
	}
	want := lines(cache, started)
	for i := range want {
		want[i] = strings.Replace(want[i], "claude () reset", "claude on runner laptop reset", 1)
	}
	if got := lines(host.s, 0); len(want) != 12 || !slices.Equal(got, want) {
		t.Fatalf("host =\n%s\nrunner =\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAHostActsOnARunnersFactsWithoutDoingTheRunnersWork(t *testing.T) {
	ctx := context.Background()
	f := newRunnerWorker(t)
	alerts := func(want ...string) {
		t.Helper()
		events, err := f.s.AlertEventsAfterCursor(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		if got := noteLines(events); !slices.Equal(got, append([]string{}, want...)) {
			t.Fatalf("alerts = %q, want %q", got, want)
		}
	}
	unwatched := func(want int) {
		t.Helper()
		if u, err := f.s.Unwatched(ctx, true); err != nil || len(u.Tasks) != want {
			t.Fatalf("unwatched = %v, %v; want %d", u.Tasks, err, want)
		}
	}
	alerts()
	f.apply(t, RunnerItem{Name: "quiet", Status: RuleReminded})
	alerts()
	if lost, err := f.s.LostReminders(ctx, 0); err != nil || len(lost) != 0 {
		t.Fatalf("the host would send the runner's reminder itself: %+v, %v", lost, err)
	}
	f.apply(t, RunnerItem{Name: "sent", Detail: "reminder, 90 bytes"}, RunnerItem{Name: "blocked", Detail: "Proceed?"})
	alerts("attempt.blocked a1: Proceed?")
	unwatched(1)
	reset := f.now.Add(time.Hour).UTC().Format(time.RFC3339)
	f.apply(t, RunnerItem{Name: "working"}, RunnerItem{Name: "limited", Detail: "limit", Until: reset})
	alerts("attempt.limited a1: limit (~" + reset + ")")
	unwatched(0)
	*f.now = f.now.Add(time.Hour)
	unwatched(1)
	f.apply(t, RunnerItem{Name: "working"}, RunnerItem{Name: "limited", Detail: "limit", Until: "9999-12-31T23:59:59Z"})
	unwatched(1)
}
