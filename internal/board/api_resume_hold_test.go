package board_test

import (
	"context"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestAHeldSupervisorCarriesItsReasonAndAHeldResumeItem(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	first, ok, err := fx.st.LatestSupervisor(ctx)
	if err != nil || !ok {
		t.Fatalf("latest supervisor: %v", err)
	}
	if _, err := fx.st.EndSupervisor(ctx, first.ID, state.AttemptInterrupted, "luvus server restarted"); err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	_, once := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if once.Supervisor == nil || once.Supervisor.ResumeHold != "" {
		t.Fatalf("one crash = %+v, want no hold", once.Supervisor)
	}
	second, err := fx.st.AddSupervisor(ctx, state.SupervisorSpec{Harness: first.Harness, Model: first.Model, Effort: first.Effort, Argv: first.Argv, Session: first.Session})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.SupervisorRunning(ctx, second.ID, state.Terminal{ServerGeneration: "g2", TerminalID: "t2", PaneID: "4", PID: 43, StartMarker: "901"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.EndSupervisor(ctx, second.ID, state.AttemptInterrupted, "luvus server restarted"); err != nil {
		t.Fatal(err)
	}
	_, held := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if held.Supervisor == nil || held.Supervisor.ResumeHold != state.ResumeHoldLine {
		t.Fatalf("two crashes = %+v, want resume_hold %q", held.Supervisor, state.ResumeHoldLine)
	}
	var resume *board.APINeed
	for i := range held.Needs.Items {
		if held.Needs.Items[i].Kind == "resume" {
			resume = &held.Needs.Items[i]
		}
	}
	if resume == nil || resume.Word != "HELD" || resume.Title != "The supervisor is held: it "+state.ResumeHoldLine {
		t.Fatalf("resume item = %+v", resume)
	}
	failed, err := fx.st.AddSupervisor(ctx, state.SupervisorSpec{Harness: first.Harness, Model: first.Model, Effort: first.Effort, Argv: first.Argv, Session: first.Session})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.EndSupervisor(ctx, failed.ID, state.AttemptFailed, "terminal create refused"); err != nil {
		t.Fatal(err)
	}
	_, after := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if after.Supervisor == nil || after.Supervisor.ResumeHold != state.ResumeHoldLine || !after.Supervisor.Resumable {
		t.Fatalf("after a failed Resume = %+v, want the hold kept and Resume offered", after.Supervisor)
	}
	resume = nil
	for i := range after.Needs.Items {
		if after.Needs.Items[i].Kind == "resume" {
			resume = &after.Needs.Items[i]
		}
	}
	if resume == nil || resume.Word != "HELD" {
		t.Fatalf("resume item after a failed Resume = %+v", resume)
	}
}
