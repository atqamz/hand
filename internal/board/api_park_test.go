package board_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestAParkedTaskIsListedInInboxWithoutItsFailure(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	_, before := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if !slices.ContainsFunc(before.Needs.Items, func(n board.APINeed) bool { return n.Ref == "a2" }) {
		t.Fatalf("fixture has no failure need on a2: %+v", before.Needs.Items)
	}
	if _, err := fx.st.Transition(context.Background(), 2, state.StatusInbox, state.TransitionOpts{Note: "paused by operator"}); err != nil {
		t.Fatal(err)
	}
	_, after := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if slices.ContainsFunc(after.Needs.Items, func(n board.APINeed) bool { return n.Ref == "a2" }) {
		t.Fatalf("a parked task keeps its failure need: %+v", after.Needs.Items)
	}
	if after.Tasks.Active != before.Tasks.Active-1 || after.Tasks.Inbox != before.Tasks.Inbox+1 {
		t.Fatalf("counts %+v -> %+v", before.Tasks, after.Tasks)
	}
	_, tasks := apiInto[board.APITasks](t, h, "/api/v1/tasks")
	var parked *board.APITaskRow
	for _, g := range tasks.Groups {
		for i, row := range g.Tasks {
			if row.Ref == "t2" {
				parked = &g.Tasks[i]
				if g.Name != "Inbox" {
					t.Fatalf("t2 is in group %q", g.Name)
				}
			}
		}
	}
	if parked == nil || parked.Status != state.StatusInbox {
		t.Fatalf("t2 row = %+v", parked)
	}
	_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/t2")
	if detail.Task.Status != state.StatusInbox {
		t.Fatalf("task = %+v", detail.Task)
	}
	last := detail.Events[0]
	if last.Kind != "task.inbox" || last.Detail != "active->inbox: paused by operator" {
		t.Fatalf("events = %+v", detail.Events)
	}
}

func TestAReaderDoesNotHideAFailedWorker(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	h := fx.handler()
	row := func() string {
		_, tasks := apiInto[board.APITasks](t, h, "/api/v1/tasks")
		for _, g := range tasks.Groups {
			for _, r := range g.Tasks {
				if r.Ref == "t2" {
					return r.State
				}
			}
		}
		return ""
	}
	if got := row(); got != "failing" {
		t.Fatalf("fixture has t2 in state %q", got)
	}
	a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{TaskID: 2, Reader: true, Harness: "claude", Model: "sonnet", Argv: []string{"/bin/claude", "x"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "9", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	r, err := fx.st.FinishReader(ctx, a.ID, state.ReportDone, "> fine")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AckReport(ctx, r.ID, "supervisor"); err != nil {
		t.Fatal(err)
	}
	_, status := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if !slices.ContainsFunc(status.Needs.Items, func(n board.APINeed) bool { return n.Ref == "a2" }) {
		t.Fatalf("a reader hid the failed worker: %+v", status.Needs.Items)
	}
	if got := row(); got != "failing" {
		t.Fatalf("t2 is %q after a reader", got)
	}
}
