package cli

import (
	"context"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

const reminderText = "[hand v1 reminder] Your turn ended without a report, so nobody knows how your task stands.\n" +
	"If the work is finished, blocked or waits for something outside, report that now, as the report instructions in your brief say.\n" +
	"If it is not finished, go on with it. Do not report `done` for work that is not done."

func (w *watcher) canRemind(ctx context.Context, a state.Attempt, s luvus.Screen) (bool, error) {
	if a.Status != state.AttemptRunning || a.RunnerID != 0 || s.TerminalID != a.TerminalID ||
		!harness.EmptyComposer(a.Harness, s.Text) || harness.Interrupted(a.Harness, s.Text) || harness.Waiting(a.Harness, s.Text) || harness.Background(a.Harness, s.Text) {
		return false, nil
	}
	if cache, err := w.st.RunnerCache(ctx); err != nil || cache {
		return false, err
	}
	why, _, err := w.st.LeftSpare(ctx, a)
	return why == "", err
}

func (w *watcher) endReminder(ctx context.Context, attemptID int64, bytes int, why string) error {
	return detached(ctx, func(ctx context.Context) error { return w.st.EndReminder(ctx, attemptID, bytes, why) })
}

func (w *watcher) remind(ctx context.Context, c luvus.Client, a state.Attempt) error {
	return w.endReminder(ctx, a.ID, len(reminderText), typeWorker(ctx, w.st, c, a, reminderText))
}

func (w *watcher) lostReminders(ctx context.Context) error {
	done, err := w.st.LastEventSeq(ctx)
	if err != nil {
		return err
	}
	lost, err := w.st.LostReminders(ctx, w.reminded)
	if err != nil {
		return err
	}
	for _, r := range lost {
		if err := w.endReminder(ctx, r.AttemptID, 0, "may have arrived: Hand stopped while it typed it"); err != nil {
			return err
		}
	}
	w.reminded = done
	return nil
}
