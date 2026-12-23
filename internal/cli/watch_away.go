package cli

import (
	"context"
	"fmt"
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

type outage struct {
	since, reached time.Time
	seq            int64
	wait           time.Duration
	told           bool
	luvus, alerts  said
}

func (w *watcher) sayOnce(last *said, text string) {
	if now := w.r.env.Now(); text != last.text || now.Sub(last.at) >= sayAgain {
		*last = said{text, now}
		w.say(text)
	}
}

func (w *watcher) reached(ctx context.Context) {
	w.out.reached, w.out.since, w.out.told = w.r.env.Now(), time.Time{}, false
	if err := w.st.LuvusBack(ctx); err != nil {
		w.sayOnce(&w.out.alerts, "alert feed: "+err.Error())
	}
}

func (w *watcher) lost(ctx context.Context, cause error) {
	now := w.r.env.Now()
	if !w.out.reached.IsZero() && now.Sub(w.out.reached) >= retryLimit*reconnectDelay {
		w.out.wait, w.out.luvus = 0, said{}
	}
	w.out.reached = time.Time{}
	if w.out.since.IsZero() {
		seq, err := w.st.LastEventSeq(ctx)
		if err != nil {
			w.sayOnce(&w.out.alerts, "alert feed: "+err.Error())
		}
		w.out.since, w.out.seq = now, seq
	}
	if cause != nil {
		w.sayOnce(&w.out.luvus, "luvus: "+cause.Error())
	}
}

func (w *watcher) retry(ctx context.Context) {
	w.out.wait = min(max(2*w.out.wait, reconnectDelay), retryLimit*reconnectDelay)
	next := time.After(w.out.wait)
	for ctx.Err() == nil {
		if err := w.alertWhileAway(ctx); err != nil && ctx.Err() == nil {
			w.sayOnce(&w.out.alerts, "alert feed: "+err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-next:
			return
		case <-time.After(retryAlerts * reconnectDelay):
		}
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
		text := ref + " needs you (" + state.ReportRef(o.Report.ID) + "): " + o.Report.Summary()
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
	text := fmt.Sprintf("Hand cannot work with Luvus since %s, so workers, the supervisor and wakes stand still. Hand keeps trying; see `%s luvus show`.", w.out.since.Local().Format("15:04"), w.r.env.command())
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
