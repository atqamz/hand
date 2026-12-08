package board_test

import (
	"context"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func active(t *testing.T, st *state.Store, title string) state.Task {
	t.Helper()
	ctx := context.Background()
	if _, err := st.Project(ctx, "hand"); err != nil {
		if _, err := st.AddProject(ctx, "hand", handRepo, ""); err != nil {
			t.Fatal(err)
		}
	}
	task, err := st.AddTask(ctx, "hand", title, "")
	if err != nil {
		t.Fatal(err)
	}
	if task, err = st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	return task
}

func attempt(t *testing.T, st *state.Store, taskID int64, end, reason string) state.Attempt {
	t.Helper()
	ctx := context.Background()
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: taskID, Harness: "codex", Model: "gpt-6-luna", Effort: "low", Argv: []string{"/bin/codex", "x"}}, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if end == state.AttemptFailed {
		if a, err = st.EndAttempt(ctx, a.ID, end, reason); err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a, err = st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "3", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	if end != state.AttemptRunning {
		if a, err = st.EndAttempt(ctx, a.ID, end, reason); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func workerAttempt(t *testing.T, st *state.Store, taskID int64) state.Attempt {
	t.Helper()
	ctx := context.Background()
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: taskID, Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}}, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if a, err = st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "3", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	return a
}
