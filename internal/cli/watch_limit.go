package cli

import (
	"context"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

func (w *watcher) limitStands(ctx context.Context, c luvus.Client, a state.Attempt, status string) (bool, error) {
	if status == "blocked" {
		return false, nil
	}
	last, err := w.st.LastAttemptEvent(ctx, a.ID)
	if err != nil || last != "attempt.limited" {
		return false, err
	}
	if ag, err := c.Explain(ctx, a.PaneID); err != nil || ag.Status == "working" {
		return false, nil
	}
	s, err := c.Read(ctx, a.PaneID, luvus.ScreenLines)
	if err != nil {
		return false, nil
	}
	line, ok := harness.LimitAt(a.Harness, s.Text, time.Local, w.r.env.Now())
	if refusal, refused := harness.Refusal(a.Harness, s.Text); refused {
		line, ok = state.Refused+refusal, true
	}
	seen, err := w.st.LastLimit(ctx, a.ID)
	if err != nil || !ok || shown(line) != shown(seen) {
		return false, err
	}
	delete(w.blockedPending, a.ID)
	return true, nil
}
