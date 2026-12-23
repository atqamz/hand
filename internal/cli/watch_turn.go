package cli

import (
	"context"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

type paneTurn struct {
	ref, harness, pane string
	session            func() string
}

func (w *watcher) turnBegan(ref, born, status string) (from time.Time) {
	if w.begun == nil {
		w.begun = map[string]time.Time{}
	}
	switch status {
	case "working":
		if at, seen := w.begun[ref]; !seen {
			w.begun[ref], _ = time.Parse(time.RFC3339Nano, born)
		} else if at.IsZero() {
			w.begun[ref] = w.r.env.Now()
		}
	case "idle", "done":
		from = w.begun[ref]
		w.begun[ref] = time.Time{}
	}
	return from
}

func (w *watcher) attemptTurn(ctx context.Context, a state.Attempt) paneTurn {
	return paneTurn{state.AttemptRef(a.ID), a.Harness, a.PaneID, func() string {
		if a.Harness == "codex" {
			return (&codexSource{transcriptSource{w, a.Harness}}).attemptSession(ctx, a)
		}
		return argvValue(a.Argv, "--session-id")
	}}
}

func (w *watcher) liftLimit(ctx context.Context, c luvus.Client, t paneTurn, from time.Time) error {
	if from.IsZero() {
		return nil
	}
	limit, ok, err := w.st.ActiveLimit(ctx, t.harness)
	if err != nil || !ok || !from.After(limit.Since) {
		return err
	}
	s, err := c.Read(ctx, t.pane, luvus.ScreenLines)
	if err != nil {
		return nil
	}
	if stands, _ := harness.LimitStands(t.harness, s.Text); stands {
		return nil
	}
	if _, failed := harness.APIError(t.harness, s.Text); failed {
		return nil
	}
	session := t.session()
	if session == "" {
		return nil
	}
	if w.proofs == nil {
		w.proofs = &transcript.Reader{Paths: w.r.transcriptPaths()}
	}
	if w.proofs.Refresh(ctx, t.harness, session, w.r.home) != nil {
		return nil
	}
	read := w.proofs.Status(t.harness, session)
	if at, err := time.Parse(time.RFC3339Nano, read.AnsweredAt); err != nil || at.Before(from) {
		return nil
	}
	return w.st.LiftLimit(ctx, t.harness, harness.LimitProvider(t.harness), t.ref, read.AnsweredBy, from)
}
