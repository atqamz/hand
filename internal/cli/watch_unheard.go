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
	from, seq    int64
	alerted, rev int64
	still        time.Time
}

func (w *watcher) turnSeen(ctx context.Context) error {
	seq, err := w.st.LastEventSeq(ctx)
	w.unheard.heard = seq
	return err
}

func (w *watcher) unansweredWake(ctx context.Context, c luvus.Client, caps luvus.Capabilities) error {
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil || !ok || sup.Status != state.AttemptRunning || !sup.Managed(caps.ServerGeneration) || sup.Switching() {
		return err
	}
	wake, ok, err := w.st.UnansweredWake(ctx, sup, max(w.unheard.base, w.unheard.heard))
	if err != nil || !ok {
		return err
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
	if err != nil || s.TerminalID != sup.TerminalID {
		return nil
	}
	now := w.r.env.Now()
	if w.unheard.still.IsZero() || s.ContentRevision != w.unheard.rev {
		w.unheard.rev, w.unheard.still = s.ContentRevision, now
	}
	again := wake.From == w.unheard.from && w.unheard.seq != 0
	_, limited := harness.Limit(sup.Harness, s.Text)
	if limited || again && wake.Seq == w.unheard.seq || now.Sub(wake.At) < stuckWakeAfter || now.Sub(w.unheard.still) < update.StillFor {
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
		w.unheard.from, w.unheard.seq = wake.From, wake.Seq
		w.say(state.SupervisorRef(sup.ID) + ": no turn followed a wake, sending it again")
		w.deliver(ctx, c, caps)
		return nil
	}
	if w.unheard.alerted == wake.Seq || !again && now.Sub(wake.At) < 2*stuckWakeAfter {
		return nil
	}
	w.unheard.alerted = wake.Seq
	w.alert(ctx, "supervisor.stalled", "supervisor", state.SupervisorRef(sup.ID)+" stalled: no turn follows a wake that Hand typed")
	return nil
}
