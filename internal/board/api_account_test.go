package board_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestAPINamesTheAccountOfASupervisorAndAnAttempt(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	h := fx.handler()
	for _, tc := range []struct{ stored, want string }{{"work", "work"}, {state.DefaultAccount, ""}} {
		live, _, err := fx.st.LiveSupervisor(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if live.ID != 0 {
			if _, err := fx.st.EndSupervisor(ctx, live.ID, state.AttemptExited, "test"); err != nil {
				t.Fatal(err)
			}
		}
		sup, err := fx.st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Account: tc.stored, Argv: []string{"/bin/claude"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fx.st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
			t.Fatal(err)
		}
		task, err := fx.st.AddTask(ctx, "hand", "Account "+tc.stored, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
			t.Fatal(err)
		}
		a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "sonnet", Account: tc.stored, Argv: []string{"/bin/claude"}}, filepath.Join(t.TempDir(), "worktrees"))
		if err != nil {
			t.Fatal(err)
		}
		_, status := apiInto[board.APIStatus](t, h, "/api/v1/status")
		if status.Supervisor == nil || status.Supervisor.Account != tc.want {
			t.Fatalf("supervisor on %s = %+v", tc.stored, status.Supervisor)
		}
		_, detail := apiInto[board.APIAttemptDetail](t, h, "/api/v1/attempt/"+state.AttemptRef(a.ID))
		if detail.Attempt.Account != tc.want {
			t.Fatalf("attempt on %s = %+v", tc.stored, detail.Attempt)
		}
	}
}
