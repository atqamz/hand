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
	ag, err := c.Explain(ctx, a.PaneID)
	if err != nil {
		if status == "working" && terminalFault(ctx, c, err) {
			return false, nil
		}
		return w.limitUnread(ctx, c, a.ID, err)
	}
	if ag.Status == "working" {
		return false, nil
	}
	s, err := c.Read(ctx, a.PaneID, luvus.ScreenLines)
	if err != nil {
		return w.limitUnread(ctx, c, a.ID, err)
	}
	line, ok := harness.LimitAt(a.Harness, s.Text, time.Local, w.r.env.Now())
	if refusal, refused := harness.Refusal(a.Harness, s.Text); refused {
		line, ok = state.Refused+refusal, true
	} else if stands, known := harness.LimitStands(a.Harness, s.Text); known && !stands {
		return false, nil
	}
	seen, err := w.st.LastLimit(ctx, a.ID)
	if err != nil || !ok || shown(line) != shown(seen) {
		return false, err
	}
	if until, known := harness.LimitUntil(a.Harness, seen, time.Local, w.r.env.Now()); known && !until.After(w.r.env.Now()) {
		return false, nil
	}
	delete(w.blockedPending, a.ID)
	return true, nil
}

func (w *watcher) limitUnread(ctx context.Context, c luvus.Client, id int64, err error) (bool, error) {
	if !terminalFault(ctx, c, err) {
		return false, err
	}
	delete(w.blockedPending, id)
	return true, nil
}
