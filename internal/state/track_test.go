package state

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTrackRecordCountsEndedAttemptsPerSpec(t *testing.T) {
	now := fixed
	path := t.TempDir() + "/hand.db"
	s, err := Open(path, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	seedProject(t, s)
	if _, err := s.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	step := func(min int) { now = fixed.Add(time.Duration(min) * time.Minute) }
	task := func(title string) int64 {
		tk, err := s.AddTask(ctx, "hand", title, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Transition(ctx, tk.ID, StatusActive); err != nil {
			t.Fatal(err)
		}
		return tk.ID
	}
	start := func(taskID int64, model string) int64 {
		spec := claudeSpec
		spec.TaskID, spec.Model = taskID, model
		a, err := s.AddAttempt(ctx, spec, "/w")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AttemptRunning(ctx, a.ID, Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	note := func(id int64, kind string) {
		if err := s.NoteAttempt(ctx, id, kind, "x"); err != nil {
			t.Fatal(err)
		}
	}
	report := func(id int64, status string) {
		r, err := s.AddReport(ctx, id, status, "body")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AckReport(ctx, r.ID, "supervisor"); err != nil {
			t.Fatal(err)
		}
	}
	end := func(id int64) {
		if _, err := s.EndAttempt(ctx, id, AttemptExited, ""); err != nil {
			t.Fatal(err)
		}
	}
	done := func(taskID int64) {
		if _, err := s.Transition(ctx, taskID, StatusDone); err != nil {
			t.Fatal(err)
		}
	}

	t1 := task("one")
	step(0)
	a1 := start(t1, "sonnet")
	note(a1, "sent")
	note(a1, "sent")
	note(a1, "quiet")
	note(a1, "blocked")
	report(a1, ReportStuck)
	step(5)
	end(a1)
	a2 := start(t1, "sonnet")
	step(15)
	report(a2, ReportDone)
	step(60)
	end(a2)
	done(t1)

	t2 := task("two")
	step(100)
	read := func() {
		spec := claudeSpec
		spec.Model = "opus"
		spec.TaskID, spec.Reader = t2, true
		a, err := s.AddAttempt(ctx, spec, "/w")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AttemptRunning(ctx, a.ID, Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
			t.Fatal(err)
		}
		end(a.ID)
	}
	read()
	a3 := start(t2, "opus")
	if _, _, reminded, err := s.RecordTurnEnd(ctx, a3, "", true); err != nil || !reminded {
		t.Fatalf("RecordTurnEnd = %v, %v", reminded, err)
	}
	if e := lastEvent(t, s, "attempt.quiet"); e.Wakes() {
		t.Fatalf("a reminded turn end wakes: %+v", e)
	}
	note(a3, "sent")
	step(130)
	report(a3, ReportDone)
	end(a3)
	read()
	done(t2)

	t3 := task("three")
	start(t3, "opus")

	t4 := task("four")
	step(200)
	a4 := start(t4, "haiku")
	report(a4, ReportDone)
	end(a4)

	t5 := task("five")
	step(210)
	a5 := start(t5, "haiku")
	end(a5)
	if _, err := s.Transition(ctx, t5, StatusAbandoned); err != nil {
		t.Fatal(err)
	}

	got, err := s.TrackRecord(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Track{
		{Harness: "claude", Model: "haiku", Effort: "low", N: 2, Median: 0, Timed: true},
		{Harness: "claude", Model: "opus", Effort: "low", N: 1, FirstTry: 1, Sent: 1, Median: 30, Timed: true},
		{Harness: "claude", Model: "sonnet", Effort: "low", N: 2, Reattempt: 1, Stuck: 1, Sent: 2, Wakes: 2, Median: 10, Timed: true},
	}
	if len(got) != len(want) {
		t.Fatalf("track = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("track[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestTrackRecordEmpty(t *testing.T) {
	s, _ := openTest(t)
	got, err := s.TrackRecord(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("track = %+v, %v", got, err)
	}
}

func TestTrackRecordCountsEventsOfOneAttemptAmongManyEvents(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	seedProject(t, s)
	if _, err := s.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTask(ctx, "hand", "offsets task ids from attempt ids", ""); err != nil {
		t.Fatal(err)
	}
	models := []string{"haiku", "opus", "sonnet"}
	note := func(id int64, kind string, n int) {
		if n == 0 {
			return
		}
		if _, err := s.db.Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i < ?)
			INSERT INTO event(at, kind, task_id, detail) SELECT ?, 'attempt.' || ?, (SELECT task_id FROM attempt WHERE id = ?), 'a' || ? || ': x' FROM c`, n, fixed.Format(time.RFC3339), kind, id, id); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 12 {
		k := i % 3
		tk, err := s.AddTask(ctx, "hand", "task", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Transition(ctx, tk.ID, StatusActive); err != nil {
			t.Fatal(err)
		}
		spec := claudeSpec
		spec.TaskID, spec.Model = tk.ID, models[k]
		a, err := s.AddAttempt(ctx, spec, "/w")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AttemptRunning(ctx, a.ID, Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
			t.Fatal(err)
		}
		note(a.ID, "working", 100)
		note(a.ID, "quiet", 3*k)
		note(a.ID, "blocked", 1)
		note(a.ID, "sent", k+2)
		if _, err := s.db.Exec(`INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'attempt.sent', ?, ?)`, fixed.Format(time.RFC3339), tk.ID+1000, AttemptRef(a.ID)+": x"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.EndAttempt(ctx, a.ID, AttemptExited, ""); err != nil {
			t.Fatal(err)
		}
	}
	var events int
	if err := s.db.QueryRow(`SELECT count(*) FROM event`).Scan(&events); err != nil || events < 1000 {
		t.Fatalf("events = %d, %v", events, err)
	}
	got, err := s.TrackRecord(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Track{
		{Harness: "claude", Model: "haiku", Effort: "low", N: 4, Sent: 8, Wakes: 4},
		{Harness: "claude", Model: "opus", Effort: "low", N: 4, Sent: 12, Wakes: 16},
		{Harness: "claude", Model: "sonnet", Effort: "low", N: 4, Sent: 16, Wakes: 28},
	}
	if len(got) != len(want) {
		t.Fatalf("track = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("track[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func queryPlan(t *testing.T, s *Store, q string, args ...any) []string {
	t.Helper()
	rows, err := s.db.Query(`EXPLAIN QUERY PLAN `+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	return plan
}

func TestTrackQuerySearchesEventsByKindAndTask(t *testing.T) {
	s, _ := openTest(t)
	plan := queryPlan(t, s, trackQuery)
	searches := 0
	for _, d := range plan {
		if strings.Contains(d, " event") && !strings.Contains(d, "SEARCH event USING INDEX event_kind_task (kind=? AND task_id=?)") {
			t.Fatalf("event is not searched by kind and task: %q in %q", d, plan)
		}
		if strings.Contains(d, "SEARCH event") {
			searches++
		}
	}
	if searches != 2 {
		t.Fatalf("plan = %q, want two searches of event", plan)
	}
}

func TestEventsAfterWalksTheCursorNotTheKindIndex(t *testing.T) {
	s, _ := openTest(t)
	kinds := []string{"attempt.quiet", "attempt.reported", "decision.asked"}
	for _, where := range []string{"", staleWake} {
		q, args := eventsAfterQuery(where, 5, kinds, 50)
		plan := queryPlan(t, s, q, args...)
		if !slices.Contains(plan, "SEARCH event USING INTEGER PRIMARY KEY (rowid>?)") || strings.Contains(strings.Join(plan, "\n"), "event_kind_task") {
			t.Fatalf("plan = %q, want a search from the cursor and no use of event_kind_task", plan)
		}
	}
}
