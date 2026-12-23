package state

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

var claudeSpec = AttemptSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "--model", "sonnet", "fix it"}}

func readerReport(t *testing.T, s *Store, taskID int64, body string) {
	t.Helper()
	ctx := context.Background()
	spec := claudeSpec
	spec.TaskID, spec.Reader = taskID, true
	a, err := s.AddAttempt(ctx, spec, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttemptRunning(ctx, a.ID, Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	r, err := s.AddReport(ctx, a.ID, ReportDone, body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AckReport(ctx, r.ID, "supervisor"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndAttempt(ctx, a.ID, AttemptExited, ""); err != nil {
		t.Fatal(err)
	}
}

func activeTask(t *testing.T, s *Store) Task {
	t.Helper()
	seedProject(t, s)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	task, err := s.AddTask(ctx, "hand", "Fix login", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, task.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestFinishReaderIsForALocalReaderOnly(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	spec := claudeSpec
	spec.TaskID, spec.Reader, spec.RunnerID = task.ID, true, 1
	if _, err := s.AddAttempt(ctx, spec, "/w"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a reader on a runner = %v, want ErrInvalid", err)
	}
	spec = claudeSpec
	spec.TaskID = task.ID
	a, err := s.AddAttempt(ctx, spec, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttemptRunning(ctx, a.ID, Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishReader(ctx, a.ID, ReportDone, "body"); !errors.Is(err, ErrConflict) {
		t.Fatalf("finish a worker = %v, want ErrConflict", err)
	}
	if got, err := s.Attempt(ctx, a.ID); err != nil || got.Status != AttemptRunning {
		t.Fatalf("attempt = %+v, %v", got, err)
	}
	if _, err := s.EndAttempt(ctx, a.ID, AttemptStopped, "over"); err != nil {
		t.Fatal(err)
	}
	spec.Reader = true
	reader, err := s.AddAttempt(ctx, spec, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttemptRunning(ctx, reader.ID, Terminal{ServerGeneration: "g", TerminalID: "u", PaneID: "3", PID: 2, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	if r, err := s.FinishReader(ctx, reader.ID, ReportDone, "body"); err != nil || !r.Reader {
		t.Fatalf("finish a reader = %+v, %v, want a reader's report", r, err)
	}
}

func TestAttemptNeedsTheHomesFleet(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	task, err := s.AddTask(ctx, "hand", "Fix login", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, task.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	spec := claudeSpec
	spec.TaskID = task.ID
	if _, err := s.AddAttempt(ctx, spec, t.TempDir()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("add without a fleet = %v, want ErrNotFound", err)
	}
}

func TestAttemptLifecycle(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	f, err := s.Fleet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := claudeSpec
	spec.TaskID = task.ID
	a, err := s.AddAttempt(ctx, spec, "/home/me/.hand/worktrees")
	if err != nil || a.ID != 1 || a.Status != AttemptLaunching {
		t.Fatalf("add = %+v, %v", a, err)
	}
	if a.Worktree != filepath.Join("/home/me/.hand/worktrees", "t1-a1") || a.Branch != "hand/"+f.ID+"/t1-a1" {
		t.Fatalf("layout = %s %s", a.Worktree, a.Branch)
	}
	term := Terminal{ServerGeneration: "g1", TerminalID: "tid", PaneID: "2", PID: 42, StartMarker: "900"}
	if _, err := s.AttemptRunning(ctx, a.ID, term); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttemptRunning(ctx, a.ID, term); !errors.Is(err, ErrConflict) {
		t.Fatalf("second running err = %v", err)
	}
	if _, err := s.CleanAttempt(ctx, a.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("clean live err = %v", err)
	}
	ended, err := s.EndAttempt(ctx, a.ID, AttemptStopped, "stopped by operator")
	if err != nil || ended.Status != AttemptStopped || ended.EndedAt == "" {
		t.Fatalf("end = %+v, %v", ended, err)
	}
	if _, err := s.EndAttempt(ctx, a.ID, AttemptExited, "late"); !errors.Is(err, ErrConflict) {
		t.Fatalf("end twice err = %v", err)
	}
	got, err := s.Attempt(ctx, a.ID)
	if err != nil || got.Terminal != term || !slices.Equal(got.Argv, spec.Argv) || got.Reason != "stopped by operator" {
		t.Fatalf("read back = %+v, %v", got, err)
	}
	if _, err := s.CleanAttempt(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CleanAttempt(ctx, a.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("clean twice err = %v", err)
	}
	if err := s.NoteAttempt(ctx, a.ID, "sent", "12 bytes"); err != nil {
		t.Fatal(err)
	}
	events, _ := s.RecentEvents(ctx, 1)
	if events[0].Kind != "attempt.sent" || events[0].Detail != "a1: 12 bytes" {
		t.Fatalf("note event = %+v", events[0])
	}
}

func TestAddAttemptNeedsAnActiveTaskWithoutALiveAttempt(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	task, _ := s.AddTask(ctx, "hand", "Fix login", "")
	spec := claudeSpec
	spec.TaskID = task.ID
	if _, err := s.AddAttempt(ctx, spec, "/w"); !errors.Is(err, ErrConflict) {
		t.Fatalf("inbox task err = %v", err)
	}
	missing := spec
	missing.TaskID = 99
	if _, err := s.AddAttempt(ctx, missing, "/w"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing task err = %v", err)
	}
	if _, err := s.Transition(ctx, task.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddAttempt(ctx, spec, "/w"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddAttempt(ctx, spec, "/w"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second live attempt err = %v", err)
	}
	bad := spec
	bad.Harness = "gemini"
	if _, err := s.AddAttempt(ctx, bad, "/w"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad harness err = %v", err)
	}
}

func TestAddAttemptAcceptsOpencode(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	spec := AttemptSpec{TaskID: task.ID, Harness: "opencode", Argv: []string{"/usr/bin/opencode", "--auto", "--prompt", "fix it"}}
	if a, err := s.AddAttempt(context.Background(), spec, t.TempDir()); err != nil || a.Harness != "opencode" {
		t.Fatalf("add = %+v, %v", a, err)
	}
}

func TestTaskCannotCloseWithALiveAttempt(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	spec := claudeSpec
	spec.TaskID = task.ID
	a, err := s.AddAttempt(ctx, spec, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, task.ID, StatusDone); !errors.Is(err, ErrConflict) {
		t.Fatalf("done with live attempt err = %v", err)
	}
	if _, err := s.EndAttempt(ctx, a.ID, AttemptFailed, "launch failed"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, task.ID, StatusDone); err != nil {
		t.Fatal(err)
	}
}

func TestAttemptListsAndLatest(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	spec := claudeSpec
	spec.TaskID = task.ID
	for range 3 {
		a, err := s.AddAttempt(ctx, spec, "/w")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.EndAttempt(ctx, a.ID, AttemptFailed, "x"); err != nil {
			t.Fatal(err)
		}
	}
	last, err := s.AddAttempt(ctx, spec, "/w")
	if err != nil {
		t.Fatal(err)
	}
	live, err := s.LiveAttempts(ctx)
	if err != nil || len(live) != 1 || live[0].ID != last.ID {
		t.Fatalf("live = %+v, %v", live, err)
	}
	recent, err := s.Attempts(ctx, task.ID, 2)
	if err != nil || len(recent) != 2 || recent[0].ID != 3 || recent[1].ID != 4 {
		t.Fatalf("recent = %+v, %v", recent, err)
	}
	latest, ok, err := s.LatestAttempt(ctx, task.ID)
	if err != nil || !ok || latest.ID != 4 {
		t.Fatalf("latest = %+v, %v, %v", latest, ok, err)
	}
	if _, err := s.Attempts(ctx, 0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("limit 0 err = %v", err)
	}
	if _, err := s.Project(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project err = %v", err)
	}
	if p, err := s.Project(ctx, "hand"); err != nil || p.Repo != handRepo {
		t.Fatalf("project = %+v, %v", p, err)
	}
}

func TestAttemptEventsNameOnlyTheAttemptAndKeepTheNewest(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	spec := claudeSpec
	spec.TaskID = task.ID
	one, err := s.AddAttempt(ctx, spec, "/w")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"first", "second", "third"} {
		if err := s.NoteAttempt(ctx, one.ID, "blocked", d); err != nil {
			t.Fatal(err)
		}
	}
	events, more, err := s.AttemptEvents(ctx, task.ID, one.ID, 10)
	if err != nil || more || len(events) != 4 || events[0].Kind != "attempt.launching" || events[3].Detail != "a1: third" {
		t.Fatalf("events = %+v, %v, %v", events, more, err)
	}
	events, more, err = s.AttemptEvents(ctx, task.ID, one.ID, 2)
	if err != nil || !more || len(events) != 2 || events[0].Detail != "a1: second" {
		t.Fatalf("limited events = %+v, %v, %v", events, more, err)
	}
	if events, _, _ = s.AttemptEvents(ctx, task.ID, 10, 10); len(events) != 0 {
		t.Fatalf("a10 events = %+v", events)
	}
	if _, _, err := s.AttemptEvents(ctx, task.ID, one.ID, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("limit 0 err = %v", err)
	}
}

func TestSetAttemptModelRecordsOnlyChanges(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	task := activeTask(t, s)
	a, err := s.AddAttempt(ctx, AttemptSpec{TaskID: task.ID, Harness: "opencode", Argv: []string{"/bin/opencode", "x"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, effort := range []string{"", "", "high"} {
		if err := s.SetAttemptModel(ctx, a.ID, "anthropic/claude-sonnet-5-5", effort); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Attempt(ctx, a.ID)
	events, _ := s.TaskEvents(ctx, task.ID, 50)
	changed := 0
	for _, e := range events {
		if e.Kind == "model.changed" {
			changed++
		}
	}
	if got.Model != "anthropic/claude-sonnet-5-5" || got.Effort != "high" || changed != 2 {
		t.Fatalf("attempt = %+v, changes = %d", got, changed)
	}
	if _, err := s.EndAttempt(ctx, a.ID, AttemptFailed, "done"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAttemptModel(ctx, a.ID, "late", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Attempt(ctx, a.ID); got.Model != "anthropic/claude-sonnet-5-5" {
		t.Fatalf("ended attempt model = %q", got.Model)
	}
}

func TestAttemptSwitchedRepointsTheTerminalOfARunningAttemptOnly(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	spec := claudeSpec
	spec.TaskID = task.ID
	a, err := s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first := Terminal{ServerGeneration: "g1", TerminalID: "t1", PaneID: "p1", PID: 10, StartMarker: "m1"}
	second := Terminal{ServerGeneration: "g1", TerminalID: "t2", PaneID: "p2", PID: 20, StartMarker: "m2"}
	if _, err := s.AttemptSwitched(ctx, a.ID, second, "x", "m", "", false); !errors.Is(err, ErrConflict) {
		t.Fatalf("switch of a launching attempt = %v, want ErrConflict", err)
	}
	if _, err := s.AttemptRunning(ctx, a.ID, first); err != nil {
		t.Fatal(err)
	}
	switched, err := s.AttemptSwitched(ctx, a.ID, second, "switched to local/m2", "local/m2", "deep", false)
	if err != nil || switched.Model != "local/m2" || switched.Effort != "deep" {
		t.Fatalf("switched = %+v, %v", switched, err)
	}
	got, err := s.Attempt(ctx, a.ID)
	if err != nil || got.Terminal != second || got.Status != AttemptRunning || !slices.Equal(got.Argv, spec.Argv) || got.Model != "local/m2" || got.Effort != "deep" {
		t.Fatalf("attempt = %+v, %v", got, err)
	}
	if _, err := s.AttemptSwitched(ctx, a.ID, second, "back on local/m2 deep", "local/m2", "deep", false); err != nil {
		t.Fatal(err)
	}
	changed, err := s.EventsAfter(ctx, 0, []string{"model.changed"}, 10)
	if err != nil || len(changed) != 1 || changed[0].Detail != AttemptRef(a.ID)+": local/m2 deep" {
		t.Fatalf("model.changed events = %+v, %v", changed, err)
	}
	if _, err := s.AttemptSwitched(ctx, a.ID, second, "x", "local/m2", "deep", false); err != nil {
		t.Fatal(err)
	}
	events, err := s.EventsAfter(ctx, 0, []string{"attempt.switched"}, 10)
	if err != nil || len(events) != 3 || events[0].Detail != AttemptRef(a.ID)+": switched to local/m2, pane p2" {
		t.Fatalf("events = %+v, %v", events, err)
	}
	if _, err := s.EndAttempt(ctx, a.ID, AttemptStopped, "done"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttemptSwitched(ctx, a.ID, first, "x", "m", "", false); !errors.Is(err, ErrConflict) {
		t.Fatalf("switch of an ended attempt = %v, want ErrConflict", err)
	}
}
