package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/state"
)

const (
	awayAfter   = 5 * time.Minute
	sayAgain    = time.Hour
	retryLimit  = 60
	retryAlerts = 4
)

type said struct {
	text string
	at   time.Time
}

type unreadBookmark struct {
	since time.Time
	told  bool
	said  said
}

func (w *watcher) stillHome(ctx context.Context) error {
	err := w.r.stillHome()
	if err == nil {
		w.bookmark = unreadBookmark{}
		return nil
	}
	if errors.Is(err, errHomeMoved) {
		return err
	}
	now, b := w.r.env.Now(), &w.bookmark
	if b.since.IsZero() {
		b.since = now
	}
	w.sayOnce(&b.said, "home check: "+err.Error())
	if !b.told && now.Sub(b.since) >= awayAfter {
		b.told = true
		w.alert(ctx, "supervisor.blocked", "supervisor", fmt.Sprintf("Hand cannot check since %s whether this fleet's home moved (%s). The watcher goes on and keeps trying.", b.since.Local().Format("15:04"), err))
	}
	return nil
}

func (w *watcher) alertAlong(ctx context.Context) {
	var seen int64
	var failed said
	tick := time.NewTicker(retryAlerts * reconnectDelay)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		w.record(ctx)
		seq, err := w.st.LastEventSeq(ctx)
		if err == nil && seq != seen {
			before := w.unstored.Load()
			if err = w.alertEvents(ctx); err == nil && w.unstored.Load() == before {
				seen = seq
			}
		}
		if err != nil && ctx.Err() == nil {
			w.sayOnce(&failed, "alert feed: "+err.Error())
		}
	}
}

type outage struct {
	since, reached time.Time
	seq            int64
	wait           time.Duration
	cause          string
	told           bool
	luvus, alerts  said
}

func (w *watcher) sayOnce(last *said, text string) {
	if now := w.r.env.Now(); text != last.text || now.Sub(last.at) >= sayAgain {
		*last = said{text, now}
		w.say(text)
	}
}

func (o *outage) backOff(now time.Time) {
	if !o.reached.IsZero() && now.Sub(o.reached) >= retryLimit*reconnectDelay {
		o.wait, o.luvus = 0, said{}
	}
	o.reached = time.Time{}
	o.wait = min(max(2*o.wait, reconnectDelay), retryLimit*reconnectDelay)
}

func (w *watcher) reached(ctx context.Context) {
	w.out.reached, w.out.since, w.out.told = w.r.env.Now(), time.Time{}, false
	if err := w.st.LuvusBack(ctx); err != nil {
		w.sayOnce(&w.out.alerts, "alert feed: "+err.Error())
	}
}

func (w *watcher) lost(ctx context.Context, cause error) {
	now := w.r.env.Now()
	w.out.backOff(now)
	if w.out.since.IsZero() {
		seq, err := w.st.LastEventSeq(ctx)
		if err != nil {
			w.sayOnce(&w.out.alerts, "alert feed: "+err.Error())
		}
		w.out.since, w.out.seq = now, seq
	}
	if cause != nil {
		w.out.cause = strings.TrimPrefix(cause.Error(), state.ErrConflict.Error()+": ")
		w.sayOnce(&w.out.luvus, "luvus: "+cause.Error())
	}
}

func (w *watcher) retry(ctx context.Context) {
	next := time.After(w.out.wait)
	for ctx.Err() == nil {
		w.alertIfAway(ctx)
		select {
		case <-ctx.Done():
			return
		case <-next:
			return
		case <-time.After(retryAlerts * reconnectDelay):
		}
	}
}

func (w *watcher) alertWhile(ctx context.Context, try func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		try()
	}()
	for {
		select {
		case <-done:
			return
		case <-time.After(retryAlerts * reconnectDelay):
			w.alertIfAway(ctx)
		}
	}
}

func (w *watcher) alertIfAway(ctx context.Context) {
	if w.out.since.IsZero() || ctx.Err() != nil {
		return
	}
	if err := w.alertWhileAway(ctx); err != nil && ctx.Err() == nil {
		w.sayOnce(&w.out.alerts, "alert feed: "+err.Error())
	}
}

func (w *watcher) alertWhileAway(ctx context.Context) error {
	if err := w.alertEvents(ctx); err != nil {
		return err
	}
	if w.r.env.Now().Sub(w.out.since) < awayAfter {
		return nil
	}
	sup, supervised, err := w.st.LiveSupervisor(ctx)
	if err != nil {
		return err
	}
	if !w.out.told {
		if err := w.alertAway(ctx, supervised); err != nil {
			return err
		}
	}
	if !w.notify {
		return nil
	}
	from := w.out.seq
	if supervised {
		from = min(from, sup.WakeCursor)
	}
	reports, err := w.st.ReportsForOperator(ctx, from)
	if err != nil {
		return err
	}
	for _, o := range reports {
		ref := state.AttemptRef(o.Attempt)
		what := " needs you ("
		if o.Report.Status == state.ReportProgress {
			what = " has a step for you ("
		}
		text := ref + what + state.ReportRef(o.Report.ID) + "): " + o.Report.Summary()
		inserted, err := w.st.AlertReport(ctx, o.Seq, ref, text, w.appURL(ctx, ref))
		if err != nil {
			return err
		}
		if inserted {
			w.say(text)
			w.send(ctx, "attempt.blocked", ref, text)
		}
	}
	return nil
}

func (w *watcher) alertAway(ctx context.Context, supervised bool) error {
	live, err := w.st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	timers, err := w.st.Timers(ctx)
	if err != nil {
		return err
	}
	inputs, err := w.st.PendingSupervisorInputs(ctx)
	if err != nil {
		return err
	}
	if !supervised && len(live)+len(timers)+len(inputs) == 0 {
		return nil
	}
	text := fmt.Sprintf("Hand cannot work with Luvus since %s (%s). Until it is back, the supervisor gets no wake and Hand cannot see the workers. Hand keeps trying.", w.out.since.Local().Format("15:04"), w.out.cause)
	if w.notify {
		raised, err := w.st.AlertLuvusAway(ctx, text, w.appURL(ctx, "supervisor"))
		if err != nil {
			return err
		}
		if raised {
			w.say(text)
			w.send(ctx, "supervisor.blocked", "supervisor", text)
		}
	} else {
		w.say(text)
	}
	w.out.told = true
	return nil
}
