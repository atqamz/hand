package cli

import (
	"context"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

var runnersLooked = func() {}

func (w *watcher) silentRunners(ctx context.Context) error {
	now := w.r.env.Now().Round(0)
	if w.looked.IsZero() || now.Before(w.looked) || now.Sub(w.looked) >= state.RunnerSilentAfter {
		w.watching = now
	}
	w.looked = now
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
