package cli

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/budget"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/update"
)

const stallAlert = time.Hour

type rest struct {
	sup    int64
	rev    int64
	since  time.Time
	worked time.Time
}

func (w *watcher) stall(ctx context.Context, c luvus.Client, caps luvus.Capabilities) error {
	p, err := harness.LoadPolicy(w.r.home)
	if err != nil {
		p.Stall = harness.DefaultStall
		if !w.policyWarned {
			w.policyWarned = true
			w.say(harness.PolicyFile + " unreadable, stall wakes use the defaults: " + err.Error())
		}
	}
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil {
		return err
	}
	if p.Stall.Off || !ok || !sup.Managed(caps.ServerGeneration) || sup.Switching() {
		w.rest = rest{}
		return nil
	}
	if w.rest.sup != sup.ID {
		w.rest = rest{sup: sup.ID}
	}
	busy, err := w.busyAttempts(ctx, c, caps)
	if err != nil {
		return err
	}
	if slices.Contains(slices.Collect(maps.Values(busy)), true) {
		w.rest.worked = w.r.env.Now()
	}
	_, shareFault := budget.Shares(w.r.env.Getenv, w.r.env.Now())
	u, err := w.st.UnwatchedSeeing(ctx, true, busy, shareFault != nil)
	if err != nil || len(u.Tasks) == 0 {
		return err
	}
	now := u.At
	ag, err := c.Explain(ctx, sup.PaneID)
	if err != nil {
		return nil
	}
	if ag.Status == "working" {
		w.rest.worked = now
	}
	if ag.Status != "idle" && ag.Status != "done" {
		return nil
	}
	s, err := c.Read(ctx, sup.PaneID, luvus.ScreenLines)
	if err != nil {
		return nil
	}
	if w.rest.since.IsZero() || s.ContentRevision != w.rest.rev {
		w.rest.rev, w.rest.since = s.ContentRevision, now
	}
	if _, limited := harness.Limit(sup.Harness, s.Text); limited || now.Sub(w.rest.since) < update.StillFor {
		return nil
	}
	pending, err := w.st.PendingSupervisorInputs(ctx)
	if err != nil || len(pending) > 0 {
		return err
	}
	due := u.Since.Add(p.Stall.After)
	if u.Stalls > 0 {
		due = u.Last.Add(p.Stall.Delay(u.Stalls))
	}
	if now.Before(due) || now.Before(w.rest.worked.Add(p.Stall.After)) {
		return nil
	}
	if held, err := w.startsHeld(ctx, u.Tasks); err != nil || held {
		return err
	}
	text := stalled(u)
	if err := w.st.NoteSupervisor(ctx, sup.ID, "stalled", text+". Start a worker, arm a timer with `"+w.r.env.command()+" wake`, or finish the task."); err != nil {
		return err
	}
	line := state.SupervisorRef(sup.ID) + " stalled: " + text
	if u.Idle >= stallAlert && w.unheard.alerted == 0 && (u.Stalls == 0 || u.Last.Sub(u.Since) < stallAlert) {
		w.alert(ctx, "supervisor.stalled", "supervisor", line)
	} else {
		w.say(line)
	}
	w.deliver(ctx, c, caps)
	return nil
}

func (w *watcher) busyAttempts(ctx context.Context, c luvus.Client, caps luvus.Capabilities) (map[int64]bool, error) {
	live, err := w.st.LiveAttempts(ctx)
	if err != nil {
		return nil, err
	}
	busy := map[int64]bool{}
	for _, a := range live {
		if a.Status != state.AttemptRunning || a.Reader || a.RunnerID != 0 || a.ServerGeneration != caps.ServerGeneration {
			continue
		}
		if _, held := w.heldAt[a.ID]; held {
			busy[a.ID] = true
			continue
		}
		ag, err := c.Explain(ctx, a.PaneID)
		if err != nil {
			continue
		}
		switch ag.Status {
		case "working":
			busy[a.ID] = true
		case "idle", "done":
			if s, err := c.Read(ctx, a.PaneID, luvus.ScreenLines); err == nil && s.TerminalID == a.TerminalID {
				busy[a.ID] = harness.Background(a.Harness, s.Text)
			}
		}
	}
	return busy, nil
}

func stalled(u state.Unwatched) string {
	refs := make([]string, len(u.Tasks))
	for i, id := range u.Tasks {
		refs[i] = state.TaskRef(id)
	}
	names, verb := refs[0], " is active"
	if n := len(refs); n > 1 {
		names, verb = strings.Join(refs[:n-1], ", ")+" and "+refs[n-1], " are active"
	}
	text := names + verb + ", no attempt is working, idle " + u.IdleFor()
	if u.Far.ID != 0 {
		text += "; " + state.TimerRef(u.Far.ID) + " is armed but due in " + state.Ahead(u.FarIn)
	}
	return text
}

func (w *watcher) timers(ctx context.Context, c luvus.Client, caps luvus.Capabilities) error {
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil || !ok || !sup.Managed(caps.ServerGeneration) {
		return err
	}
	fired, err := w.st.FireTimers(ctx)
	if err != nil || len(fired) == 0 {
		return err
	}
	for _, line := range fired {
		w.say("timer.fired " + line)
	}
	w.deliver(ctx, c, caps)
	return nil
}

func fireLimitResets(ctx context.Context, st *state.Store) error {
	_, err := st.FireLimitResets(ctx, harness.ContinuesAtReset)
	return err
}

func (w *watcher) limits(ctx context.Context, c luvus.Client, caps luvus.Capabilities) error {
	if w.workers {
		return fireLimitResets(ctx, w.st)
	}
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil || !ok || !sup.Managed(caps.ServerGeneration) {
		return err
	}
	fired, err := w.st.FireLimitResets(ctx, harness.ContinuesAtReset)
	if err != nil {
		return err
	}
	open, err := w.st.FireOpenShares(ctx, w.share)
	if err != nil {
		return err
	}
	if fired = append(fired, open...); len(fired) == 0 {
		return nil
	}
	for _, line := range fired {
		w.say("limit.reset " + line)
	}
	w.deliver(ctx, c, caps)
	return nil
}
