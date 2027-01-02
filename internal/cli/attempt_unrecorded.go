package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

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

func startedNothing(err error) error { return startedNo("worker", "hand attempt start", err) }

func startedNo(role, again string, err error) error {
	f, ok := state.Diagnose(err)
	if !ok {
		return err
	}
	next := f.Fix
	if again != "" {
		next += ", then run `" + again + "` again"
	}
	return state.Explained(fmt.Sprintf("%s, so Hand started no %s; %s (SQLite: %s)", f.What, role, next, f.SQLite), err)
}

func unrecorded(happened, next string, err error) string {
	return fmt.Sprintf("%s, but Hand could not record it; %s (%s)", happened, next, faultWords(err))
}

func (r *runner) noWorkerMark(ref string) string {
	return filepath.Join(r.home, "locks", ref+".noworker")
}

func (r *runner) markedNoWorker(ref string) bool {
	_, err := os.Stat(r.noWorkerMark(ref))
	return err == nil
}

func (r *runner) dropMark(ref string) error {
	if err := os.Remove(r.noWorkerMark(ref)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (r *runner) waitAttempt(st *state.Store, id int64) (func(), error) {
	unlock, held, err := r.attemptLock(st, id, false)
	if err == nil && !held {
		fmt.Fprintf(r.env.Stderr, "hand: waiting for the command that starts or changes %s; if it never ends, end that command\n", state.AttemptRef(id))
		unlock, _, err = r.attemptLock(st, id, true)
	}
	return unlock, err
}

func (r *runner) holdLaunch(st *state.Store, id int64) (func(), error) {
	unlock, _, err := r.attemptLock(st, id, true)
	if err != nil {
		return nil, err
	}
	if err := r.dropMark(state.AttemptRef(id)); err != nil {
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
	_ = r.dropMark(state.AttemptRef(id))
	return nil
}

func (r *runner) failUnrecordedSupervisor(ctx context.Context, st *state.Store, sup *state.Supervisor) error {
	ref := state.SupervisorRef(sup.ID)
	if sup.Status != state.AttemptLaunching || !r.markedNoWorker(ref) {
		return nil
	}
	_, err := st.EndSupervisor(ctx, sup.ID, state.AttemptFailed, "launch failed and left no supervisor")
	if err != nil && !errors.Is(err, state.ErrConflict) {
		return err
	}
	_ = r.dropMark(ref)
	sup.Status = state.AttemptFailed
	return nil
}

func (r *runner) failLaunch(ctx context.Context, st *state.Store, a state.Attempt, err error) error {
	if errors.Is(err, errLaunchUnknown) {
		return err
	}
	_, endErr := st.EndAttempt(ctx, a.ID, state.AttemptFailed, err.Error())
	return r.noneRuns("worker", state.AttemptRef(a.ID), "hand attempt start", err, endErr)
}

func (r *runner) noneRuns(role, ref, again string, err, endErr error) error {
	wait := ""
	if endErr != nil && !errors.Is(endErr, state.ErrConflict) && os.WriteFile(r.noWorkerMark(ref), nil, 0o600) != nil {
		wait = " once " + launchGrace.String() + " have passed"
	}
	var next []string
	for _, cause := range []error{err, endErr} {
		if f, ok := state.Diagnose(cause); ok {
			next = append(next, f.Fix)
			break
		}
	}
	switch {
	case again != "":
		next = append(next, "run `"+again+"` again"+wait)
	case wait != "":
		next = append(next, "start another"+wait)
	}
	words := fmt.Sprintf("%s did not start, because %s", ref, faultWords(err))
	if again != "" {
		words = "no " + role + " runs: " + words
	}
	if len(next) > 0 {
		words += "; " + strings.Join(next, ", then ")
	}
	return state.Explained(words, errors.Join(err, endErr))
}

func unstopped(ref, show string, pid int, err, stopped error) error {
	words := fmt.Sprintf("%s may still run, do not start another: Hand could not record its pane (%s) and could not stop it (%v); end process %d if it still runs. Hand tries the stop again %s after the start; look with `%s`", ref, faultWords(err), stopped, pid, launchGrace, show)
	return state.Explained(words, errors.Join(errLaunchUnknown, err, stopped))
}

func liveSupervisorError(sup state.Supervisor) error {
	err := fmt.Errorf("%w: supervisor %s is already live", state.ErrConflict, state.SupervisorRef(sup.ID))
	created, perr := time.Parse(time.RFC3339Nano, sup.CreatedAt)
	if sup.Status != state.AttemptLaunching || perr != nil {
		return err
	}
	until := created.Add(launchGrace + time.Second).Truncate(time.Second).Format(time.RFC3339)
	return fmt.Errorf("%w: its start did not finish, so a supervisor may run as it; Hand fails it after %s, once its terminal is closed", err, until)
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
