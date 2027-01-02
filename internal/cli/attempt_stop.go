package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/luvus"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var stopGrace = 5 * time.Second

var killGrace = 2 * time.Second

func init() {
	attemptCommands["stop"] = cmdAttemptStop
	attemptCommands["clean"] = cmdAttemptClean
}

func rootAlive(pid int, marker string) bool {
	m, err := luvus.ProcStartMarker(pid)
	return err == nil && m == marker
}

func waitGone(pid int, marker string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if !rootAlive(pid, marker) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return !rootAlive(pid, marker)
}

func stopWorker(ctx context.Context, c luvus.Client, t luvus.Terminal, who requester) (string, requester, error) {
	if err := stopRoot(t.Root.PID, t.Root.StartMarker); err != nil {
		return "", who, err
	}
	id, err := c.CloseID(ctx, t)
	if id != "" {
		who.luvus = id
	}
	if err != nil && !alreadyClosed(err) {
		return "Its process is gone, but its terminal did not close (" + runtimeErr(err).Error() + "); it closes when the Luvus server restarts", who, nil
	}
	return "", who, nil
}

func alreadyClosed(err error) bool {
	switch luvus.Code(err) {
	case "stale_terminal", "stale_route", "terminal_gone":
		return true
	}
	return false
}

func cmdAttemptStop(r *runner, args []string) error {
	pos, err := parse(flags("attempt stop"), args, 1)
	if err != nil {
		return err
	}
	id, err := parseID("a", pos[0])
	if err != nil {
		return err
	}
	if done, err := r.onRunner("attempt.stop", runnerpkg.AttemptOrder{Attempt: id}); done {
		return err
	}
	return r.withAttempts(func(ctx context.Context, st *state.Store, c luvus.Client) error {
		unlock, err := r.waitAttempt(st, id)
		if err != nil {
			return err
		}
		defer unlock()
		a, err := runningAttempt(ctx, st, id)
		if err != nil {
			return err
		}
		to, reason, note := state.AttemptExited, "root process already gone"+r.startFailureNote(a), ""
		who := r.requester()
		if rootAlive(a.PID, a.StartMarker) {
			if note, who, err = stopWorker(ctx, c, terminal(a.Terminal), who); err != nil {
				return err
			}
			to, reason = state.AttemptStopped, "stopped by operator"
		}
		sweepWorktree(a.Worktree)
		_, groupErr := r.endWorkerGroup(ctx, a)
		ended, err := st.EndAttempt(ctx, id, to, who.note(reason))
		if err != nil {
			return err
		}
		r.warnUsageError(state.AttemptRef(id), r.storeAttemptUsage(ctx, st, ended))
		ref := state.AttemptRef(id)
		var d toon.Doc
		d.Field("attempt", ref)
		d.Field("status", ended.Status)
		d.Field("reason", ended.Reason)
		if groupErr != nil {
			d.Field("warn", groupErr.Error())
		}
		r.fieldWarn(&d)
		d.Help(withNote(note, "Remove its worktree when done with it: `hand attempt clean "+ref+"`")...)
		return r.print(&d)
	})
}

func cmdAttemptClean(r *runner, args []string) error {
	set := flags("attempt clean")
	discard := set.Bool("discard", false, "remove the worktree even with uncommitted changes")
	keep := set.Bool("keep-scratch", false, "leave the attempt's scratch folder and the harness's scratch directory, and print them; `hand attempt gc` lists them once the worktree is gone")
	pos, err := parse(set, args, 1)
	if err != nil {
		return err
	}
	id, err := parseID("a", pos[0])
	if err != nil {
		return err
	}
	if done, err := r.onRunner("attempt.clean", runnerpkg.AttemptOrder{Attempt: id, Discard: *discard, KeepScratch: *keep}); done {
		return err
	}
	return r.withAttempts(func(ctx context.Context, st *state.Store, c luvus.Client) error {
		a, err := st.Attempt(ctx, id)
		if err != nil {
			return err
		}
		ref := state.AttemptRef(id)
		switch {
		case a.Live():
			return fmt.Errorf("%w: attempt %s is %s; stop it first", state.ErrConflict, ref, a.Status)
		case a.CleanedAt != "":
			return fmt.Errorf("%w: attempt %s is already cleaned", state.ErrConflict, ref)
		}
		if sock := r.foreignSocket(a.Terminal); sock != "" {
			return fmt.Errorf("%w: attempt %s belongs to another luvus (%s), so its worktree may hold that luvus's live worker; nothing was removed", state.ErrConflict, ref, sock)
		}
		task, err := st.Task(ctx, a.TaskID)
		if err != nil {
			return err
		}
		project, err := st.Project(ctx, task.Project)
		if err != nil {
			return err
		}
		g, err := repoGit(ctx, st, project)
		if err != nil {
			return err
		}
		var groupErr error
		endGroup := func() { _, groupErr = r.endWorkerGroup(ctx, a) }
		if err := removeWorktree(ctx, c, g, a.Worktree, a.Branch, *discard, endGroup); err != nil {
			return err
		}
		if _, err := st.CleanAttempt(ctx, id); err != nil {
			return err
		}
		flock.Remove(r.lockPath(ref))
		var d toon.Doc
		d.Field("attempt", ref)
		d.Field("removed", a.Worktree)
		if groupErr != nil {
			d.Field("warn", groupErr.Error())
		}
		if dirs := scanScratch(append(r.leftovers(a.Harness, a.Worktree), r.scratchDir(a)), 0, time.Now()); len(dirs) > 0 {
			if *keep {
				rows, _ := scratchRows(dirs)
				d.Rows("scratch_kept", scratchFields, rows)
			} else {
				removed, warns := removeScratch(dirs)
				for _, w := range warns {
					d.Field("warn", w)
				}
				if len(removed) > 0 {
					rows, _ := scratchRows(removed)
					d.Rows("scratch_removed", scratchFields, rows)
				}
			}
		}
		if cached, err := st.Cached(ctx); err != nil {
			return err
		} else if cached {
			if err := errors.Join(r.sweepKept(ctx, st, id), dropAttached(r.home, id)); err != nil {
				d.Field("warn", "a copy of an attached file or of a file for the host could not be removed: "+err.Error())
			}
			waiting, err := st.WaitingFiles(ctx, id)
			if err != nil {
				return err
			}
			waitingRows(&d, "files_on_their_way", waiting)
		}
		if a.Branch != "" {
			d.Help("Branch " + a.Branch + " is kept; delete it with `git -C " + project.Repo + " branch -D " + a.Branch + "` once merged")
		}
		return r.print(&d)
	})
}

func removeWorktree(ctx context.Context, c luvus.Client, g gitcfg.Repo, dir, branch string, discard bool, evict func()) error {
	if _, err := ownFolder(dir); errors.Is(err, fs.ErrNotExist) {
		if err := forgetWorktree(ctx, g, dir, branch, discard); err != nil {
			return err
		}
		if evict != nil {
			evict()
		}
		return nil
	} else if err != nil {
		return err
	}
	lost, err := lostWorktree(ctx, g, dir)
	if err != nil {
		return err
	}
	holdsWork := func() error {
		if discard {
			return nil
		}
		co, err := openCheckout(ctx, g, dir, branch, lost)
		if err != nil {
			return err
		}
		defer co.close()
		changed, held, err := co.changes(ctx)
		if err != nil {
			return err
		}
		if len(changed) > 0 {
			if lost {
				return fmt.Errorf("%w: worktree %s is left from a removal that failed and differs from branch %s in %s; copy what you need out of it, then pass --discard", state.ErrConflict, dir, branch, namePaths(changed))
			}
			return fmt.Errorf("%w: worktree %s has uncommitted changes; commit them or pass --discard", state.ErrConflict, dir)
		}
		if len(held) > 0 {
			return fmt.Errorf("%w: worktree %s holds a git repository of its own, which would be deleted with its commits: %s; copy what you need out of it, then pass --discard", state.ErrConflict, dir, namePaths(held))
		}
		n, err := co.Git(ctx, "rev-list", "--count", co.head, "--not", "--branches", "--tags", "--remotes")
		if err != nil {
			return err
		}
		if n = strings.TrimSpace(n); n != "0" {
			return fmt.Errorf("%w: worktree %s has %s commit(s) on no branch, tag or remote; they would be lost, pass --discard", state.ErrConflict, dir, n)
		}
		return nil
	}
	if err := holdsWork(); err != nil {
		return err
	}
	if evict != nil {
		if err := closeTerminalsUnder(ctx, c, dir); err != nil {
			return err
		}
		sweepWorktree(dir)
		evict()
	}
	if lost || evict != nil {
		if err := holdsWork(); err != nil {
			return err
		}
	}
	if lost {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("worktree %s is left from a removal that failed and still cannot be deleted; fix this and clean it again: %w", dir, err)
		}
		return nil
	}
	rm := []string{"worktree", "remove"}
	if discard {
		rm = append(rm, "--force")
	}
	if err := g.In(dir).Check(ctx); err != nil {
		return err
	}
	_, err = g.Git(ctx, append(rm, dir)...)
	return err
}

func closeTerminalsUnder(ctx context.Context, c luvus.Client, dir string) error {
	roots := realRoots(dir)
	terms, err := c.Inventory(ctx)
	if err != nil {
		return runtimeErr(err)
	}
	terms = slices.DeleteFunc(terms, func(t luvus.Terminal) bool { return !under(roots, t.CWD) })
	errs := make([]error, len(terms))
	var wg sync.WaitGroup
	for i, t := range terms {
		wg.Go(func() { errs[i] = stopRoot(t.Root.PID, t.Root.StartMarker) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	for _, t := range terms {
		if err := c.Close(ctx, t); err != nil && !alreadyClosed(err) {
			return runtimeErr(err)
		}
	}
	return nil
}

func realRoots(dir string) []string {
	roots := []string{dir}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(dir)); err == nil {
		if real := filepath.Join(parent, filepath.Base(dir)); real != dir {
			roots = append(roots, real)
		}
	}
	return roots
}

func under(roots []string, path string) bool {
	for _, root := range roots {
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func stopErr(_ string, _ requester, err error) error { return err }

func withNote(note string, lines ...string) []string {
	if note == "" {
		return lines
	}
	return append([]string{note}, lines...)
}

func worktreeDirty(st *state.Store) func(context.Context, int64) ([]string, error) {
	return func(ctx context.Context, id int64) ([]string, error) {
		a, err := st.Attempt(ctx, id)
		if err != nil {
			return nil, err
		}
		if _, err := ownFolder(a.Worktree); errors.Is(err, fs.ErrNotExist) {
			return []string{}, nil
		} else if err != nil {
			return nil, err
		}
		task, err := st.Task(ctx, a.TaskID)
		if err != nil {
			return nil, err
		}
		project, err := st.Project(ctx, task.Project)
		if err != nil {
			return nil, err
		}
		g, err := repoGit(ctx, st, project)
		if err != nil {
			return nil, err
		}
		lost, err := lostWorktree(ctx, g, a.Worktree)
		if err != nil {
			return nil, err
		}
		co, err := openCheckout(ctx, g, a.Worktree, a.Branch, lost)
		if err != nil {
			return nil, err
		}
		defer co.close()
		changed, held, err := co.changes(ctx)
		return append(changed, held...), err
	}
}
