package cli

import (
	"context"
	"errors"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

const firstTurnLimit = 5 * time.Minute

func firstTurnBlocked(e state.Event) bool {
	return e.Kind == "attempt.blocked" && state.FirstTurnBlock(e.Detail)
}

func (w *watcher) overdue(since time.Time) bool {
	return !since.IsZero() && w.r.env.Now().Sub(since) >= firstTurnLimit
}

func (w *watcher) unsent(ctx context.Context, a state.Attempt, last state.Event) (bool, error) {
	if firstTurnBlocked(last) || last.Kind != "attempt.blocked" || !harness.Prefills(a.Harness) {
		return false, nil
	}
	keys, err := w.st.LastKeys(ctx, state.AttemptRef(a.ID))
	return keys == 0, err
}

func (w *watcher) firstTurn(ctx context.Context, a state.Attempt, status string) (held bool, err error) {
	started, err := w.st.FirstTurnStarted(ctx, a.ID)
	if err != nil || started {
		return false, err
	}
	last, _, err := w.st.AttemptSignal(ctx, a.ID)
	if err != nil {
		return false, err
	}
	blocked := firstTurnBlocked(last)
	if status != "working" && status != "done" {
		if !blocked {
			return w.unsent(ctx, a, last)
		}
		if status != "blocked" {
			return true, nil
		}
		delete(w.seen, a.ID)
		return false, nil
	}
	kind := "turn_started"
	if blocked {
		kind = "working"
		w.seen[a.ID] = "working"
		w.turns[a.ID] = &turn{since: w.r.env.Now()}
	}
	if err := w.st.NoteAttempt(ctx, a.ID, kind, ""); !errors.Is(err, state.ErrConflict) {
		return false, err
	}
	return false, nil
}

func (w *watcher) firstTurns(ctx context.Context, c luvus.Client, caps luvus.Capabilities) error {
	live, err := w.st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	for _, a := range live {
		if a.Status != state.AttemptRunning || a.Reader || a.ServerGeneration != caps.ServerGeneration {
			continue
		}
		if started, err := w.st.FirstTurnStarted(ctx, a.ID); err != nil {
			return err
		} else if started {
			continue
		}
		ag, err := c.Explain(ctx, a.PaneID)
		if err != nil {
			continue
		}
		if ag.Status == "working" || ag.Status == "done" {
			if _, err := w.firstTurn(ctx, a, ag.Status); err != nil {
				return err
			}
			continue
		}
		last, _, err := w.st.AttemptSignal(ctx, a.ID)
		if err != nil {
			return err
		}
		since, _, err := w.st.TurnStart(ctx, a.ID)
		if err != nil {
			return err
		}
		if last.Kind == "attempt.blocked" {
			if unsent, err := w.unsent(ctx, a, last); err != nil {
				return err
			} else if !unsent {
				continue
			}
			since, _ = time.Parse(time.RFC3339Nano, last.At)
		}
		if !w.overdue(since) {
			continue
		}
		if input, err := w.st.LastInput(ctx, a.ID); err != nil {
			return err
		} else if !input.IsZero() && !w.overdue(input) {
			continue
		}
		ref := state.AttemptRef(a.ID)
		detail := state.FirstTurnNote(w.r.env.command() + " attempt read " + ref)
		err = w.st.NoteAttempt(ctx, a.ID, "blocked", detail)
		if errors.Is(err, state.ErrConflict) {
			continue
		}
		if err != nil {
			return err
		}
		w.alert(ctx, "attempt.blocked", ref, ref+" blocked: "+detail)
	}
	return w.supervisorFirstTurn(ctx, c, caps)
}

func (w *watcher) supervisorFirstTurn(ctx context.Context, c luvus.Client, caps luvus.Capabilities) error {
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil || !ok || sup.Status != state.AttemptRunning || sup.ServerGeneration != caps.ServerGeneration ||
		sup.Session != "" || sup.Harness == "claude" || sup.Harness == "opencode" {
		return err
	}
	if created, err := time.Parse(time.RFC3339Nano, sup.CreatedAt); err != nil || !w.overdue(created) {
		return err
	}
	unlock, ok, err := w.r.supervisorLock(false)
	if err != nil || !ok {
		return err
	}
	defer unlock()
	if err := w.r.findSession(ctx, w.st, &sup); err != nil {
		w.say("first turn of supervisor " + state.SupervisorRef(sup.ID) + ": session search: " + err.Error())
		return nil
	}
	if sup.Session != "" {
		return nil
	}
	if noted, err := w.st.SupervisorNeverStarted(ctx, sup); err != nil || noted {
		return err
	}
	ag, err := c.Explain(ctx, sup.PaneID)
	if err != nil || ag.Session != "" || ag.Status == "working" || ag.Status == "done" {
		return nil
	}
	detail := state.FirstTurnNote(w.r.env.command() + " attach supervisor")
	if err := w.st.NoteSupervisor(ctx, sup.ID, "blocked", detail); err != nil {
		return err
	}
	w.alert(ctx, "supervisor.blocked", "supervisor", "supervisor "+state.SupervisorRef(sup.ID)+" blocked: "+detail)
	return nil
}
