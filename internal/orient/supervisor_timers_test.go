package orient

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/memory"
	"github.com/atqamz/hand/internal/state"
)

func TestOrientNamesTheSupervisor(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	orient := func() string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: none\n") || strings.Contains(out, "supervisor resume") {
		t.Fatalf("none = %q", out)
	}
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: s1 claude sonnet low running\n") || strings.Contains(out, "supervisor resume") {
		t.Fatalf("running = %q", out)
	}
	if err := st.NoteSupervisor(ctx, sup.ID, "blocked", state.NoteLost+": is sonnet available?"); err != nil {
		t.Fatal(err)
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: s1 claude sonnet low running (holds messages; "+state.NoteLost+")\n") {
		t.Fatalf("held = %q", out)
	}
	if _, err := st.EndSupervisor(ctx, sup.ID, state.AttemptInterrupted, "luvus server restarted"); err != nil {
		t.Fatal(err)
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: s1 claude sonnet low interrupted\n") || !strings.Contains(out, "  - Resume the supervisor: `hand supervisor resume`\n") {
		t.Fatalf("interrupted = %q", out)
	}
	if err := st.SetSupervisorSession(ctx, sup.ID, "S"); err != nil {
		t.Fatal(err)
	}
	resumed, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "--resume", "S"}, Session: "S"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, resumed.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t2", PaneID: "3", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: s2 claude sonnet low running (resumes s1)\n") {
		t.Fatalf("resumed = %q, want the live ref and the ref the session's launch prompt named", out)
	}
}

func TestOrientJoinsOnlyTheSupervisorPartsThatExist(t *testing.T) {
	for _, c := range []struct {
		spec state.SupervisorSpec
		want string
	}{
		{state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "high"}, "supervisor: s1 claude sonnet high running\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: "anthropic/claude-sonnet-5-5"}, "supervisor: s1 opencode anthropic/claude-sonnet-5-5 running\n"},
		{state.SupervisorSpec{Harness: "codex", Effort: "low"}, "supervisor: s1 codex low running\n"},
		{state.SupervisorSpec{Harness: "agy"}, "supervisor: s1 agy running\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: strings.Repeat("m", 5000)}, "supervisor: s1 opencode " + strings.Repeat("m", 197) + "… running\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: "x", Effort: strings.Repeat("e", 100)}, "supervisor: s1 opencode x " + strings.Repeat("e", 29) + "… running\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: "ollama/llama3:8b"}, "supervisor: \"s1 opencode ollama/llama3:8b running\"\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: "openrouter/some/model:free", Effort: "high"}, "supervisor: \"s1 opencode openrouter/some/model:free high running\"\n"},
	} {
		st, home := setup(t)
		ctx := context.Background()
		c.spec.Argv = []string{"/bin/x"}
		sup, err := st.AddSupervisor(ctx, c.spec)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
			t.Fatal(err)
		}
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		if out := doc.String(); !strings.Contains(out, "\n"+c.want) {
			t.Fatalf("%+v: %q", c.spec, out)
		}
	}
}

func TestOrientWatchLine(t *testing.T) {
	st, home := setup(t)
	running, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	missing, err := Build(context.Background(), st, home, "", false, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(running.String(), "supervisor: none\nwatch: running\ntasks:") || strings.Contains(running.String(), "Start the watcher") {
		t.Fatalf("running orient =\n%s", running)
	}
	if !strings.Contains(missing.String(), "supervisor: none\nwatch: missing\ntasks:") || !strings.Contains(missing.String(), "Start the watcher: `hand watch`") {
		t.Fatalf("missing orient =\n%s", missing)
	}
}

func TestOrientTellsASessionWhetherItIsTheSupervisor(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	you := func(pane string) string {
		t.Helper()
		doc, err := Build(ctx, st, home, pane, true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(doc.String(), "\n") {
			if strings.HasPrefix(l, "you: ") {
				return l
			}
		}
		return ""
	}
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	for pane, want := range map[string]string{"": "", "2": "you: s1", "7": "you: not the supervisor"} {
		if got := you(pane); got != want {
			t.Fatalf("pane %q: %q, want %q", pane, got, want)
		}
	}
	if _, err := st.EndSupervisor(ctx, sup.ID, state.AttemptStopped, "x"); err != nil {
		t.Fatal(err)
	}
	if got := you("2"); got != "" {
		t.Fatalf("ended supervisor: %q", got)
	}
}

func TestOrientNamesUnwatchedTasks(t *testing.T) {
	home := t.TempDir()
	if err := memory.Init(home); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC)
	st, err := state.Open(filepath.Join(home, "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	orient := func() string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	one, _ := st.AddTask(ctx, "hand", "Fix login", "")
	two, _ := st.AddTask(ctx, "hand", "Write docs", "")
	if out := orient(); strings.Contains(out, "unwatched") {
		t.Fatalf("orient names unwatched tasks with none active:\n%s", out)
	}
	_, _ = st.Transition(ctx, one.ID, state.StatusActive)
	_, _ = st.Transition(ctx, two.ID, state.StatusActive)
	now = now.Add(23 * time.Minute)
	if out := orient(); !strings.Contains(out, "cursor: 6\nunwatched[2]:\n  - t1\n  - t2\nunwatched_idle: 23m\nactive[2]") {
		t.Fatalf("orient =\n%s", out)
	}
	d, err := st.Ask(ctx, one.ID, "Keep the cookie?")
	if err != nil {
		t.Fatal(err)
	}
	if out := orient(); strings.Contains(out, "unwatched") {
		t.Fatalf("orient names unwatched tasks while a decision is open:\n%s", out)
	}
	if _, err := st.Withdraw(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: two.ID, Harness: "codex", Model: "gpt-6-luna", Effort: "low", Argv: []string{"/bin/codex", "x"}}, "/w"); err != nil {
		t.Fatal(err)
	}
	if out := orient(); strings.Contains(out, "unwatched") {
		t.Fatalf("orient names unwatched tasks while an attempt runs:\n%s", out)
	}
}

func TestOrientCapsTheUnwatchedList(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for range 40 {
		task, _ := st.AddTask(ctx, "hand", "Fix login", "")
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "unwatched[15]:\n  - t1\n") || !strings.Contains(out, "  - t15\nunwatched_more: 15 of 40 shown; run `hand task list --status active --limit 500`\nunwatched_idle: <1m\n") || len(out) >= DefaultBudget.Bytes {
		t.Fatalf("orient = %d bytes\n%s", len(out), out)
	}
}

func TestOrientListsArmedTimers(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	orient := func() string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	if out := orient(); strings.Contains(out, "timers") || !strings.Contains(out, "unwatched[1]") {
		t.Fatalf("orient without timers =\n%s", out)
	}
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 30 * time.Minute, Note: "check PR 909 and its CodeRabbit review before you merge it"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTimer(ctx, state.TimerSpec{Every: 10 * time.Minute, TaskID: task.ID}); err != nil {
		t.Fatal(err)
	}
	out := orient()
	if !strings.Contains(out, "cursor: 6\ntimers[2]{id,due,note}:\n  w2,\"2026-09-26T00:10:00Z\",\"\"\n  w1,\"2026-09-26T00:30:00Z\",check PR 909 and its CodeRabbit review before…\nactive[1]") || strings.Contains(out, "unwatched") {
		t.Fatalf("orient =\n%s", out)
	}
}

func TestOrientMarksATimerBeyondTheHorizon(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 7 * time.Hour, Note: "check PR 909"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 8 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "unwatched[1]") || !strings.Contains(out, "timers[2]{id,due,note}:\n  w1,\"2026-09-26T07:00:00Z\",(beyond the horizon) check PR 909\n  w2,\"2026-09-26T08:00:00Z\",(beyond the horizon)\n") {
		t.Fatalf("orient =\n%s", out)
	}
}

func TestOrientReadsTheClockOnceForUnwatchedAndTimers(t *testing.T) {
	home := t.TempDir()
	if err := memory.Init(home); err != nil {
		t.Fatal(err)
	}
	now, tick := time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC), time.Duration(0)
	st, err := state.Open(filepath.Join(home, "hand.db"), func() time.Time {
		at := now
		now = now.Add(tick)
		return at
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 6*time.Hour + 30*time.Second}); err != nil {
		t.Fatal(err)
	}
	tick = time.Minute
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.String(); !strings.Contains(out, "unwatched[1]") || !strings.Contains(out, "(beyond the horizon)") {
		t.Fatalf("orient lists unwatched work with a timer that is not beyond the horizon:\n%s", out)
	}
}

func TestOrientMarksATimerNoManagedSupervisorFires(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 30 * time.Minute, Note: "check PR 909"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 8 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(ctx, st, home, "", true, false, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "unwatched[1]") || !strings.Contains(out, "timers[2]{id,due,note}:\n  w1,\"2026-09-26T00:30:00Z\",\"(no managed supervisor: not fired) check PR 909\"\n  w2,\"2026-09-26T08:00:00Z\",\"(no managed supervisor: not fired)\"\n") {
		t.Fatalf("orient =\n%s", out)
	}
}

func TestOrientMarksAWaitingTaskAndItsTimer(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	one, _ := st.AddTask(ctx, "hand", "Review outside PR", "")
	two, _ := st.AddTask(ctx, "hand", "Write docs", "")
	_, _ = st.Transition(ctx, one.ID, state.StatusActive)
	_, _ = st.Transition(ctx, two.ID, state.StatusActive)
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 3 * 24 * time.Hour, TaskID: one.ID, Waits: true, Note: "outside PR"}); err != nil {
		t.Fatal(err)
	}
	build := func(managed bool) string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, managed, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	out := build(true)
	for _, want := range []string{
		"unwatched[1]:\n  - t2\n",
		"timers[1]{id,due,note}:\n  w1,\"2026-09-29T00:00:00Z\",(waits t1) outside PR\n",
		"  t1,hand,Review outside PR,none,none (waits until 2026-09-29),none,0\n",
		"  t2,hand,Write docs,none,none,none,0\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient =\n%s\nmissing %q", out, want)
		}
	}
	if strings.Contains(out, "beyond the horizon") {
		t.Fatalf("a wait is no far timer:\n%s", out)
	}
	out = build(false)
	for _, want := range []string{
		"unwatched[2]:\n  - t1\n  - t2\n",
		"w1,\"2026-09-29T00:00:00Z\",\"(no managed supervisor: not fired) (waits t1) outside PR\"\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient without a managed supervisor =\n%s\nmissing %q", out, want)
		}
	}
}
