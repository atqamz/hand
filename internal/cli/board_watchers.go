package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/update"
)

var watcherSweep = 30 * time.Second

func (r *runner) keepWatchers(ctx context.Context, root string, every time.Duration) {
	failed := map[string]string{}
	var live atomic.Bool
	next := time.Now().Add(every)
	for {
		r.sweepWatchers(ctx, root, failed)
		var last error
		if f, ok := readUpdateFailure(root); ok {
			last = errors.New(f.String())
		}
		r.noteWatcher(ctx, failed, "update failure", last)
		if every > 0 && ctx.Err() == nil && !time.Now().Before(next) {
			started, err := r.startUpdate(root, &live)
			if started {
				next = time.Now().Add(every)
			}
			r.noteWatcher(ctx, failed, "update", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(watcherSweep):
		}
	}
}

func (r *runner) sweepWatchers(ctx context.Context, root string, failed map[string]string) {
	if held, _ := update.Running(root); held {
		return
	}
	entries, err := fleet.List(root)
	r.noteWatcher(ctx, failed, "", err)
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		if e.State == "ok" {
			r.noteWatcher(ctx, failed, e.ID, r.keepWatcher(ctx, root, e.ID))
		}
	}
}

func (r *runner) noteWatcher(ctx context.Context, failed map[string]string, id string, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if ctx.Err() != nil || msg == failed[id] {
		return
	}
	if msg == "" {
		delete(failed, id)
		return
	}
	failed[id] = msg
	label := "watcher " + id
	switch id {
	case "":
		label = "fleet list"
	case "update", "update failure":
		label = "update"
	}
	fmt.Fprintf(r.env.Stderr, "%s: %s\n", label, msg)
}

func (r *runner) keepWatcher(ctx context.Context, root, id string) error {
	home, err := boardHome(root, id)
	if err != nil {
		return nil
	}
	w := &runner{env: r.env, home: home, root: root, generation: r.generation}
	st, err := w.store()
	if err != nil {
		return nil
	}
	defer st.Close()
	want, err := watcherWanted(ctx, st, home)
	if err != nil || !want {
		return err
	}
	_, err = w.ensureWatcher(ctx)
	return err
}

func watcherWanted(ctx context.Context, st *state.Store, home string) (bool, error) {
	if _, live, err := st.LiveSupervisor(ctx); live || err != nil {
		return live, err
	}
	last, ok, err := st.LastStartedSupervisor(ctx)
	if err != nil || !ok || last.Status != state.AttemptInterrupted && last.Status != state.AttemptExited {
		return false, err
	}
	p, err := harness.LoadPolicy(home)
	if _, serr := os.Stat(filepath.Join(home, harness.PolicyFile)); errors.Is(serr, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && p.Supervisor.Autoresume, err
}
