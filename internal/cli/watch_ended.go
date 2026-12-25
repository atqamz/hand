package cli

import (
	"context"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

const switchedTo = "switched to "

func (w *watcher) ended(ctx context.Context, c luvus.Client, caps luvus.Capabilities) {
	last, ok, err := w.st.LastStartedSupervisor(ctx)
	if err != nil {
		w.say("supervisor: " + err.Error())
		return
	}
	if ok && last.Interrupted() && last.ID != w.tried {
		w.autoresume(ctx, c, caps)
	}
	if err := w.alertEnded(ctx); err != nil {
		w.say("alert feed: " + err.Error())
	}
}

func (w *watcher) alertEnded(ctx context.Context) error {
	all, err := w.st.Supervisors(ctx)
	if err != nil {
		return err
	}
	i := len(all) - 1
	for i >= 0 && all[i].Status == state.AttemptFailed {
		i--
	}
	if i < 0 {
		return nil
	}
	sup := all[i]
	unswitched := sup.Status == state.AttemptStopped && strings.HasPrefix(sup.Reason, switchedTo)
	if sup.ID == w.gone || sup.ResumeHold != "" || !sup.Interrupted() && !unswitched {
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, sup.EndedAt)
	if err != nil {
		return err
	}
	now := w.r.env.Now()
	if age := now.Sub(at); age < stuckWakeAfter || age > state.AlertWindow {
		return nil
	}
	text := "supervisor " + state.SupervisorRef(sup.ID) + " ended at " + board.Since(sup.EndedAt, time.Local, now) +
		" and has not come back, so reports and timers wait: press Resume or run `" + w.r.env.command() + " supervisor resume`"
	if sup.Account != "" && sup.Account != state.DefaultAccount {
		text += "; if that is refused, check " + state.AccountLabel(sup.Harness, sup.Account) + " with `" + w.r.env.command() + " account`"
	}
	if !w.notify {
		w.say(text)
		w.gone = sup.ID
		return nil
	}
	raised, err := w.st.AlertSupervisorEnded(ctx, sup.ID, text, w.appURL(ctx, "supervisor"))
	if err != nil {
		return err
	}
	w.gone = sup.ID
	if raised {
		w.say(text)
		w.send(ctx, "supervisor.blocked", "supervisor", text)
	}
	return nil
}
