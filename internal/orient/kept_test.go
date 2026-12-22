package orient

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func keptAttempt(t *testing.T, st *state.Store, title, reason string) state.Attempt {
	t.Helper()
	ctx := context.Background()
	task, err := st.AddTask(ctx, "hand", title, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	a := runningAttempt(t, st, task.ID)
	if _, err := st.EndAttempt(ctx, a.ID, state.AttemptExited, "done"); err != nil {
		t.Fatal(err)
	}
	if err := st.KeepAttempt(ctx, a.ID, reason); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestOrientKeptRowIsAbsentWhenNoWorktreeIsKept(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	finishedTask(t, st, "Done task")
	long, short := bothOutputs(t, st, home, 0, DefaultBudget)
	for _, out := range []string{long, short} {
		if strings.Contains(out, "worktree kept") || strings.Contains(out, "hand attempt show aN") || strings.Contains(out, "hand attempt clean aN") {
			t.Fatalf("orient names a kept worktree:\n%s", out)
		}
	}
}

func TestOrientKeptRowNamesTheReasonInBothForms(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	a := keptAttempt(t, st, "Fix login", "it has uncommitted changes")
	long, short := bothOutputs(t, st, home, 0, DefaultBudget)
	row := `kept: "1 worktree kept (a` + strconv.FormatInt(a.ID, 10) + `: it has uncommitted changes)"` + "\n"
	if !strings.Contains(long, row) {
		t.Fatalf("orient =\n%s\nmissing %q", long, row)
	}
	if !strings.Contains(short, row) {
		t.Fatalf("short =\n%s\nmissing %q", short, row)
	}
	if !strings.Contains(long, "`hand attempt show aN` for the reason; `hand attempt clean aN` when the work is saved elsewhere; ask with `hand decision ask` before `--discard`") {
		t.Fatalf("orient help:\n%s", long)
	}
}

func TestOrientKeptRowCapsRefsClipsReasonsAndSkipsCleanedAttempts(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	reason := strings.Repeat("unpushed commit on a branch ", 12)
	for i := range 4 {
		keptAttempt(t, st, "Kept "+strconv.Itoa(i), reason)
	}
	cleaned := keptAttempt(t, st, "Cleaned", "a process is running in it")
	if _, err := st.CleanAttempt(ctx, cleaned.ID); err != nil {
		t.Fatal(err)
	}
	long, short := bothOutputs(t, st, home, 0, DefaultBudget)
	for _, out := range []string{long, short} {
		for _, want := range []string{`kept: "4 worktrees kept (a1: `, "a2: ", "a3: ", `; and 1 more)"`} {
			if !strings.Contains(out, want) {
				t.Fatalf("output =\n%s\nmissing %q", out, want)
			}
		}
		for _, bad := range []string{"a4:", "a5:", "it has uncommitted changes", "a process is running in it", reason} {
			if strings.Contains(out, bad) {
				t.Fatalf("output =\n%s\nunexpected %q", out, bad)
			}
		}
		if !strings.Contains(out, "…") {
			t.Fatalf("reason was not clipped:\n%s", out)
		}
	}
	if len(long) >= DefaultBudget.Bytes || len(short) >= DefaultBudget.ShortBytes {
		t.Fatalf("orient %d bytes, short %d bytes", len(long), len(short))
	}
}
