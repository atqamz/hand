package cli

import (
	"context"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/update"
)

type unheardWake struct {
	base, heard  int64
	from, resent int64
	alerted, rev int64
	still        time.Time
	looked       time.Time
	late         bool
}

func (w *watcher) turnSeen(ctx context.Context, status string) error {
	if status != "working" && status != "blocked" && status != "done" {
		return nil
	}
	seq, err := w.st.LastEventSeq(ctx)
	w.unheard.heard = seq
	return err
}

func (w *watcher) unansweredWake(ctx context.Context, c luvus.Client, caps luvus.Capabilities) error {
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil || !ok || sup.Status != state.AttemptRunning || !sup.Managed(caps.ServerGeneration) || sup.Switching() {
		return err
	}
	wake, ok, err := w.st.UnansweredWake(ctx, sup, max(w.unheard.base, w.unheard.heard, w.unheard.resent))
	if err != nil {
		return err
	}
	if !ok {
		w.unheard.alerted, w.unheard.still = 0, time.Time{}
		return nil
	}
	ag, err := c.Explain(ctx, sup.PaneID)
	if err != nil {
		return nil
	}
	if ag.Status == "working" || ag.Status == "blocked" {
		w.unheard.heard = wake.Seq
		return nil
	}
	if ag.Status != "idle" && ag.Status != "done" {
		return nil
	}
	s, err := c.Read(ctx, sup.PaneID, luvus.ScreenLines)
	if err != nil {
		return nil
	}
	now := w.r.env.Now()
	late := !w.unheard.still.IsZero() && now.Sub(w.unheard.looked) > w.every+uncheckedGap
	if w.unheard.still.IsZero() || s.ContentRevision != w.unheard.rev || late && !w.unheard.late {
		w.unheard.rev, w.unheard.still = s.ContentRevision, now
	}
	w.unheard.looked, w.unheard.late = now.Round(0), late
	again := w.unheard.resent != 0 && wake.From == w.unheard.from
	_, limited := harness.Limit(sup.Harness, s.Text)
	if limited || now.Sub(wake.At) < stuckWakeAfter || now.Sub(w.unheard.still) < update.StillFor {
		return nil
	}
	pending, err := w.st.PendingSupervisorInputs(ctx)
	if err != nil || len(pending) > 0 {
		return err
	}
	drafted := sup.Harness == "claude" && !emptyPrompt(s.Text)
	if !again && !drafted {
		sent, err := w.st.ResendWake(ctx, sup.ID, wake)
		if err != nil || !sent {
			return err
		}
		w.unheard.from, w.unheard.resent = wake.From, wake.Seq
		w.say(state.SupervisorRef(sup.ID) + ": no turn followed a wake, sending it again")
		w.deliver(ctx, c, caps)
		return nil
	}
	if w.unheard.alerted == wake.From+1 || !again && now.Sub(wake.At) < 2*stuckWakeAfter {
		return nil
	}
	w.unheard.alerted = wake.From + 1
	w.alert(ctx, "supervisor.stalled", "supervisor", state.SupervisorRef(sup.ID)+" stalled: no turn follows a wake that Hand typed")
	return nil
}
