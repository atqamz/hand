package state

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestDecide(t *testing.T) {
	for _, c := range []struct {
		name string
		f    Facts
		rule string
		wake bool
	}{
		{"stuck status", Facts{Status: ReportStuck, Next: NextNone, Turn: true}, RuleStuck, true},
		{"next supervisor on progress", Facts{Status: ReportProgress, Next: NextSupervisor}, RuleStuck, true},
		{"next supervisor beats done", Facts{Status: ReportDone, Next: NextSupervisor}, RuleStuck, true},
		{"done", Facts{Status: ReportDone, Next: NextOutside, Booked: true}, RuleDone, true},
		{"handed", Facts{Status: ReportDone, Next: NextTask, TaskOpen: true, Handed: true}, RuleHanded, false},
		{"handed turn end", Facts{Status: ReportDone, Next: NextTask, Handed: true}, RuleHanded, false},
		{"next supervisor beats handed", Facts{Status: ReportDone, Next: NextSupervisor, Handed: true}, RuleStuck, true},
		{"asked", Facts{Status: ReportProgress, Next: NextOperator, Decision: true}, RuleAsked, false},
		{"unasked", Facts{Status: ReportProgress, Next: NextOperator}, RuleUnasked, true},
		{"task open", Facts{Status: ReportProgress, Next: NextTask, TaskOpen: true}, RuleTask, false},
		{"task finished", Facts{Status: ReportProgress, Next: NextTask}, RuleUnsure, true},
		{"until booked", Facts{Status: ReportProgress, Next: NextOutside, Booked: true}, RuleUntil, false},
		{"until not booked", Facts{Status: ReportProgress, Next: NextOutside}, RuleUnsure, true},
		{"working", Facts{Status: ReportProgress, Next: NextNone, Turn: true}, RuleWorking, false},
		{"none after the turn", Facts{Status: ReportProgress, Next: NextNone}, RuleUnsure, true},
		{"no next", Facts{Status: ReportProgress}, RuleUnsure, true},
		{"no report", Facts{}, RuleUnsure, true},
		{"unknown next", Facts{Status: ReportProgress, Next: "elsewhere", Turn: true}, RuleUnsure, true},
		{"unknown next beats stuck", Facts{Status: ReportStuck, Next: "elsewhere"}, RuleUnsure, true},
		{"unknown status", Facts{Status: "later", Next: NextOperator, Decision: true}, RuleUnsure, true},
	} {
		if rule, wake := Decide(c.f); rule != c.rule || wake != c.wake {
			t.Errorf("%s: Decide(%+v) = %s, %v; want %s, %v", c.name, c.f, rule, wake, c.rule, c.wake)
		}
	}
	names := map[string]bool{}
	for _, r := range wakeRules {
		names[r.name] = false
	}
	bools := []bool{false, true}
	for _, status := range []string{"", ReportProgress, ReportDone, ReportStuck, "x"} {
		for _, next := range []string{"", NextSupervisor, NextOperator, NextTask, NextOutside, NextNone, "x"} {
			for _, dec := range bools {
				for _, open := range bools {
					for _, booked := range bools {
						for i := range 4 {
							f := Facts{status, next, dec, open, booked, i&1 != 0, i&2 != 0}
							rule, wake := Decide(f)
							if _, ok := names[rule]; !ok || wake != RuleWakes(rule) {
								t.Fatalf("Decide(%+v) = %s, %v", f, rule, wake)
							}
							names[rule] = true
							if (status == "x" || next == "x") && rule != RuleUnsure {
								t.Fatalf("Decide(%+v) = %s; an unknown value must give %s", f, rule, RuleUnsure)
							}
						}
					}
				}
			}
		}
	}
	for name, hit := range names {
		if !hit {
			t.Errorf("no combination of facts gives the rule %s", name)
		}
	}
}

func TestParseNext(t *testing.T) {
	for in, want := range map[string]string{"supervisor": "supervisor", "operator": "operator", "task:t7": "task:t7", "outside": "outside", "none": "none"} {
		if got, err := ParseNext(in); err != nil || got != want {
			t.Errorf("ParseNext(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "task", "task:", "task:7", "task:t0", "task:tx", "worker", "outside:t1"} {
		if _, err := ParseNext(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseNext(%q) err = %v, want ErrInvalid", in, err)
		}
	}
}

func wakeRows(t *testing.T, s *Store) []string {
	t.Helper()
	events, err := s.EventsAfter(context.Background(), 0, nil, 500)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		if e.Wakes() {
			out = append(out, e.Kind+" "+e.Rule)
		}
	}
	return out
}

func lastEvent(t *testing.T, s *Store, kind string) Event {
	t.Helper()
	e, ok, err := s.LatestEvent(context.Background(), kind)
	if err != nil || !ok {
		t.Fatalf("no %s event: %v", kind, err)
	}
	return e
}

func TestReportNextDecidesTheWake(t *testing.T) {
	s, advance := movingStore(t)
	ctx := context.Background()
	a := runningAttempt(t, s)
	other, err := s.AddTask(ctx, "hand", "Review", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, other.ID, StatusActive); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []struct{ next, until string }{{"worker", ""}, {"task:" + TaskRef(a.TaskID), ""}, {"task:t99", ""}, {NextOperator, "until"}, {NextOutside, "soon"}, {NextOutside, "far"}} {
		var until time.Time
		switch bad.until {
		case "until":
			until = fixed.Add(time.Hour)
		case "soon":
			until = fixed.Add(10 * time.Second)
		case "far":
			until = fixed.Add(MaxWait + time.Hour)
		}
		if _, err := s.AddReportNext(ctx, a.ID, ReportProgress, "x", bad.next, until); err == nil {
			t.Fatalf("AddReportNext(%q, %v) succeeded", bad.next, until)
		}
	}
	if n, _ := s.Reports(ctx, ReportFilter{}, 10); len(n) != 0 {
		t.Fatalf("a refused report left %d rows", len(n))
	}

	if _, err := s.AddReport(ctx, a.ID, ReportProgress, "plain"); err != nil {
		t.Fatal(err)
	}
	if e := lastEvent(t, s, "attempt.reported"); e.Rule != "" || e.Wakes() {
		t.Fatalf("a progress report without --next = %+v; want no rule and no wake", e)
	}

	if _, err := s.AddReportNext(ctx, a.ID, ReportProgress, "reviewing", NextNone, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if e := lastEvent(t, s, "attempt.reported"); e.Rule != RuleWorking || e.Wakes() {
		t.Fatalf("--next none = %+v", e)
	}
	if kind, _, err := s.RecordQuiet(ctx, a.ID, ""); err != nil || kind != "attempt.quiet" {
		t.Fatalf("turn end after --next none = %s, %v; want a wake", kind, err)
	}
	if e := lastEvent(t, s, "attempt.quiet"); e.Rule != RuleUnsure || !e.Wakes() {
		t.Fatalf("turn end after --next none = %+v", e)
	}

	d, err := s.Ask(ctx, a.TaskID, "Ship it?")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddReportNext(ctx, a.ID, ReportProgress, "asked", NextOperator, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if e := lastEvent(t, s, "attempt.reported"); e.Rule != RuleAsked || e.Wakes() {
		t.Fatalf("--next operator with a decision = %+v", e)
	}
	if kind, _, err := s.RecordQuiet(ctx, a.ID, ""); err != nil || kind != "attempt.idle" {
		t.Fatalf("turn end while the operator decides = %s, %v; want no wake", kind, err)
	}
	if _, err := s.Answer(ctx, d.ID, "yes", "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddReportNext(ctx, a.ID, ReportProgress, "unasked", NextOperator, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if e := lastEvent(t, s, "attempt.reported"); e.Rule != RuleUnasked || !e.Wakes() {
		t.Fatalf("--next operator without a decision = %+v", e)
	}
	if kind, _, err := s.RecordQuiet(ctx, a.ID, ""); err != nil || kind != "attempt.idle" {
		t.Fatalf("turn end after a report that already woke = %s, %v", kind, err)
	}

	if _, err := s.AddReportNext(ctx, a.ID, ReportProgress, "waits for review", "task:"+TaskRef(other.ID), time.Time{}); err != nil {
		t.Fatal(err)
	}
	if e := lastEvent(t, s, "attempt.reported"); e.Rule != RuleTask || e.Wakes() {
		t.Fatalf("--next task = %+v", e)
	}
	if kind, _, err := s.RecordQuiet(ctx, a.ID, ""); err != nil || kind != "attempt.idle" {
		t.Fatalf("turn end while the other task runs = %s, %v", kind, err)
	}
	before := len(wakeRows(t, s))
	if _, err := s.Transition(ctx, other.ID, StatusAbandoned); err != nil {
		t.Fatal(err)
	}
	rows := wakeRows(t, s)
	if len(rows) != before+1 || rows[len(rows)-1] != "report.due task" {
		t.Fatalf("wakes after the other task finished = %v", rows[before:])
	}
	if e := lastEvent(t, s, "report.due"); e.TaskID != a.TaskID || e.Detail != AttemptRef(a.ID)+": "+ReportRef(5)+" waited on "+TaskRef(other.ID) {
		t.Fatalf("report.due = %+v", e)
	}

	before = len(wakeRows(t, s))
	due := fixed.Add(2 * time.Hour)
	r, err := s.AddReportNext(ctx, a.ID, ReportProgress, "waiting for CI\nmore", NextOutside, due)
	if err != nil {
		t.Fatal(err)
	}
	if r.Next != NextOutside || r.UntilAt != due.Format(time.RFC3339) {
		t.Fatalf("report = %+v", r)
	}
	if e := lastEvent(t, s, "attempt.reported"); e.Rule != RuleUntil || e.Wakes() {
		t.Fatalf("--next outside --until = %+v", e)
	}
	if kind, _, err := s.RecordQuiet(ctx, a.ID, ""); err != nil || kind != "attempt.idle" {
		t.Fatalf("turn end while waiting for the outside = %s, %v", kind, err)
	}
	if got := wakeRows(t, s); len(got) != before {
		t.Fatalf("wakes before the time = %v", got[before:])
	}
	waits, err := s.Waits(ctx)
	if err != nil || waits[a.TaskID].Note != "r6 waits: waiting for CI" || !waits[a.TaskID].Due.Equal(due) {
		t.Fatalf("waits = %+v, %v", waits, err)
	}

	advance(time.Hour)
	if fired, err := s.FireTimers(ctx); err != nil || len(fired) != 0 {
		t.Fatalf("fired early: %v, %v", fired, err)
	}
	advance(time.Hour + time.Minute)
	if fired, err := s.FireTimers(ctx); err != nil || len(fired) != 1 {
		t.Fatalf("fired at the time: %v, %v", fired, err)
	}
	if fired, err := s.FireTimers(ctx); err != nil || len(fired) != 0 {
		t.Fatalf("fired twice: %v, %v", fired, err)
	}
	got := wakeRows(t, s)
	if len(got) != before+1 || got[len(got)-1] != "timer.fired " {
		t.Fatalf("wakes after the time = %v", got[before:])
	}
	if waits, _ := s.Waits(ctx); len(waits) != 0 {
		t.Fatalf("waits after the timer fired = %+v", waits)
	}
}

func TestWaitSurvivesARestart(t *testing.T) {
	path := t.TempDir() + "/hand.db"
	now := fixed
	clockNow := func() time.Time { return now }
	s, err := Open(path, clockNow)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a := runningAttempt(t, s)
	if _, err := s.AddReportNext(ctx, a.ID, ReportProgress, "waits", NextOutside, fixed.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RecordQuiet(ctx, a.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	now = fixed.Add(4 * time.Hour)
	s, err = Open(path, clockNow)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if fired, err := s.FireTimers(ctx); err != nil || len(fired) != 1 {
		t.Fatalf("fired after the restart: %v, %v", fired, err)
	}
	if got := wakeRows(t, s); !slices.Equal(got, []string{"timer.fired "}) {
		t.Fatalf("wakes = %v; want exactly the timer", got)
	}
}
