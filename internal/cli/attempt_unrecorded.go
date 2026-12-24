package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/state"
)

var errPaneUnrecorded = errors.New("Hand could not record its pane and stopped it")

func faultWords(err error) string {
	if f, ok := state.Diagnose(err); ok {
		return f.What + " (SQLite: " + f.SQLite + ")"
	}
	return err.Error()
}

func startedNothing(err error) error {
	f, ok := state.Diagnose(err)
	if !ok {
		return err
	}
	return state.Explained(fmt.Sprintf("%s, so Hand started no worker; %s, then run `hand attempt start` again (SQLite: %s)", f.What, f.Fix, f.SQLite), err)
}

func unrecorded(happened, next string, err error) string {
	return fmt.Sprintf("%s, but Hand could not record it; %s (%s)", happened, next, faultWords(err))
}

func (r *runner) noWorkerMark(id int64) string {
	return filepath.Join(r.home, "locks", state.AttemptRef(id)+".noworker")
}

func (r *runner) markedNoWorker(id int64) bool {
	_, err := os.Stat(r.noWorkerMark(id))
	return err == nil
}

func (r *runner) waitAttempt(id int64) (func(), error) {
	unlock, held, err := r.attemptLock(id, false)
	if err == nil && !held {
		fmt.Fprintf(r.env.Stderr, "hand: waiting for the command that starts or changes %s; if it never ends, end that command\n", state.AttemptRef(id))
		unlock, _, err = r.attemptLock(id, true)
	}
	return unlock, err
}

func (r *runner) holdLaunch(id int64) (func(), error) {
	unlock, _, err := r.attemptLock(id, true)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(r.noWorkerMark(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func (r *runner) failUnrecorded(ctx context.Context, st *state.Store, id int64) error {
	_, err := st.EndAttempt(ctx, id, state.AttemptFailed, "launch failed and left no worker")
	if err != nil && !errors.Is(err, state.ErrConflict) {
		return err
	}
	_ = os.Remove(r.noWorkerMark(id))
	return nil
}

func (r *runner) failLaunch(ctx context.Context, st *state.Store, a state.Attempt, err error) error {
	if errors.Is(err, errLaunchUnknown) {
		return err
	}
	_, endErr := st.EndAttempt(ctx, a.ID, state.AttemptFailed, err.Error())
	next := "run `hand attempt start` again"
	if endErr != nil && !errors.Is(endErr, state.ErrConflict) && os.WriteFile(r.noWorkerMark(a.ID), nil, 0o600) != nil {
		next += " once " + launchGrace.String() + " have passed"
	}
	for _, cause := range []error{err, endErr} {
		if f, ok := state.Diagnose(cause); ok {
			next = f.Fix + ", then " + next
			break
		}
	}
	return state.Explained(fmt.Sprintf("no worker runs: %s did not start, because %s; %s", state.AttemptRef(a.ID), faultWords(err), next), errors.Join(err, endErr))
}

func unstopped(a state.Attempt, err, stopped error) error {
	ref := state.AttemptRef(a.ID)
	words := fmt.Sprintf("%s may still run, do not start another: Hand could not record its pane (%s) and could not stop it (%v). Hand tries the stop again %s after the start; look with `hand attempt show %s`", ref, faultWords(err), stopped, launchGrace, ref)
	return state.Explained(words, errors.Join(errLaunchUnknown, err, stopped))
}

func freeBranch(ctx context.Context, st *state.Store, g gitcfg.Repo, a state.Attempt) {
	prior, err := st.AttemptsByStatus(ctx, a.TaskID, []string{"stopped"}, 100)
	if err != nil {
		return
	}
	for _, p := range prior {
		if p.Status != state.AttemptFailed || p.Branch != a.Branch {
			continue
		}
		if _, err := os.Stat(filepath.Join(p.Worktree, ".git")); err == nil {
			_, _ = g.In(p.Worktree).Git(ctx, "update-ref", "--no-deref", "HEAD", "HEAD")
		}
	}
}
