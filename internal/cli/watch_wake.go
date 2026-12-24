package cli

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

const stuckWakeAfter = 5 * time.Minute

const (
	notAtPrompt       = "supervisor is not at a prompt"
	terminalChanged   = "supervisor terminal changed"
	terminalUnchecked = " terminal check failed: "
	deliveryBusy      = "another delivery is running"
	noteNotTyped      = "the resume note was not typed: "
	supervisorAsks    = "supervisor blocked: "
	trustAsks         = " is asking to trust a folder"
	sessionAwaited    = " to start its session"
)

type stuckWake struct {
	cursor int64
	since  time.Time
	raised bool
}

func waitingWake(ctx context.Context, st *state.Store, cursor int64) (string, error) {
	events, err := wakeEvents(ctx, st, cursor)
	if err != nil || len(events) == 0 {
		return "", err
	}
	return events[max(slices.IndexFunc(events, wakes), 0)].At, nil
}

func (w *watcher) refusedWake(ctx context.Context, c luvus.Client, why string) error {
	if why == deliveryBusy {
		return nil
	}
	asks := strings.HasPrefix(why, supervisorAsks) || strings.Contains(why, trustAsks)
	unchecked := strings.Contains(why, terminalUnchecked)
	if !asks && !unchecked && why != notAtPrompt && why != terminalChanged && !strings.Contains(why, sessionAwaited) && !strings.HasPrefix(why, "luvus refused ") && !strings.HasPrefix(why, noteNotTyped) {
		w.stuck = stuckWake{}
		return nil
	}
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil || !ok {
		return err
	}
	if !asks && !unchecked {
		ag, err := c.Explain(ctx, sup.PaneID)
		if err != nil {
			return nil
		}
		if ag.Status != "idle" && ag.Status != "done" {
			w.stuck = stuckWake{}
			return nil
		}
	}
	at, err := waitingWake(ctx, w.st, sup.WakeCursor)
	if err != nil || at == "" {
		return err
	}
	now := w.r.env.Now()
	if w.stuck.since.IsZero() || w.stuck.cursor != sup.WakeCursor {
		w.stuck = stuckWake{cursor: sup.WakeCursor, since: now}
	}
	if w.stuck.raised || now.Sub(w.stuck.since) < stuckWakeAfter {
		return nil
	}
	cmd := w.r.env.command()
	text := "supervisor " + state.SupervisorRef(sup.ID) + " is idle but has not taken a wake that waits since " + board.Since(at, time.Local, now) +
		": look at `" + cmd + " attach supervisor`, clear any screen or typed text there, and check `" + cmd + " doctor`"
	switch {
	case unchecked:
		text = "Luvus cannot check the terminal of supervisor " + state.SupervisorRef(sup.ID) + ", so a wake waits since " + board.Since(at, time.Local, now) +
			": look at `" + cmd + " attach supervisor`, or stop and resume the supervisor"
	case asks:
		text = "supervisor " + state.SupervisorRef(sup.ID) + " waits for a key, so a wake that waits since " + board.Since(at, time.Local, now) +
			" has not reached it: answer its screen with `" + cmd + " attach supervisor`"
	}
	if !w.notify {
		w.say(text)
		w.stuck.raised = true
		return nil
	}
	raised, err := w.st.AlertStuckWake(ctx, sup.WakeCursor, text, w.appURL(ctx, "supervisor"))
	if err != nil {
		return err
	}
	w.stuck.raised = true
	if raised {
		w.say(text)
		w.send(ctx, "supervisor.blocked", "supervisor", text)
	}
	return nil
}
