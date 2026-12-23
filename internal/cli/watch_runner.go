package cli

import (
	"context"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

var runnersLooked = func() {}

const hostSleptOver = 5 * time.Second

func (w *watcher) silentRunners(ctx context.Context) error {
	read := w.r.env.Now()
	now := read.Round(0)
	gap := now.Sub(w.looked.Round(0))
	if w.looked.IsZero() || gap < -hostSleptOver || gap >= state.RunnerSilentAfter || gap-read.Sub(w.looked) > hostSleptOver {
		w.watching = now
	}
	w.looked = read
	defer runnersLooked()
	if now.Sub(w.watching) < state.RunnerSilentAfter {
		return nil
	}
	silent, err := w.st.SilentRunners(ctx)
	if err != nil {
		return err
	}
	for _, rn := range silent {
		if w.silent[rn.Runner.ID] == rn.Runner.LastSeen {
			continue
		}
		text := board.SilentRunnerText(rn, buildID(), time.Local, now)
		if w.notify {
			raised, err := w.st.AlertSilentRunner(ctx, rn.Runner.ID, w.watching, text, w.appURL(ctx, ""))
			if err != nil {
				w.say("alert feed: " + err.Error())
				continue
			}
			if raised {
				w.say(text)
				w.send(ctx, state.RunnerSilentAlert, "runner:"+rn.Runner.Name, text)
			} else if w.r.env.Now().Round(0).Before(now) {
				continue
			}
		} else {
			w.say(text)
		}
		if w.silent == nil {
			w.silent = map[int64]string{}
		}
		w.silent[rn.Runner.ID] = rn.Runner.LastSeen
	}
	return nil
}
