package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/memory"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func init() {
	commands["init"] = cmdInit
}

func (r *runner) dbPath() string { return filepath.Join(r.home, "hand.db") }

func resolveHome(env Env, flagHome string, getwd func() (string, error)) (string, error) {
	if flagHome != "" {
		return canonical(flagHome)
	}
	wd, err := getwd()
	if err != nil {
		return "", err
	}
	found, err := findHome(wd)
	if err != nil {
		return "", err
	}
	if env.Getenv("HAND_HOME") == "" {
		return found, nil
	}
	home, err := canonical(env.Getenv("HAND_HOME"))
	if err != nil {
		return "", err
	}
	if found != "" && found != home {
		return "", fmt.Errorf("%w: HAND_HOME is %s but the working directory is inside %s; unset HAND_HOME to use %s, or run from outside it", state.ErrConflict, home, found, found)
	}
	return home, nil
}

func canonical(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	for dir, rest := abs, ""; ; dir, rest = filepath.Dir(dir), filepath.Join(filepath.Base(dir), rest) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest), nil
		}
		if filepath.Dir(dir) == dir {
			return abs, nil
		}
	}
}

func findHome(dir string) (string, error) {
	dir, err := canonical(dir)
	if err != nil {
		return "", err
	}
	for {
		info, err := os.Stat(filepath.Join(dir, "hand.db"))
		switch {
		case err == nil && info.Mode().IsRegular():
			return dir, nil
		case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return "", err
		case err != nil:
			if _, _, ok := fleet.NewestBackup(dir); ok {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

func (r *runner) needHome() error {
	if r.homeErr != nil {
		return r.homeErr
	}
	if r.home == "" {
		return fmt.Errorf("%w: not inside a fleet home; cd into one, pass --home DIR, or run `hand init` to make this folder one", state.ErrNotFound)
	}
	return r.databaseAt(r.home)
}

func (r *runner) store() (*state.Store, error) {
	if err := r.needHome(); err != nil {
		return nil, err
	}
	takeOver, err := r.preflight()
	if err != nil {
		return nil, err
	}
	st, err := state.Open(r.dbPath(), r.env.Now)
	if err != nil {
		return nil, err
	}
	if err := r.claim(st, takeOver); err != nil {
		_ = st.Close()
		return nil, err
	}
	return st, nil
}

func (r *runner) claim(st *state.Store, takeOver *fleet.HostMarker) error {
	f, err := st.Fleet(r.ctx())
	if err != nil {
		return err
	}
	if r.root == "" {
		if r.root, err = fleet.Root(r.env.Getenv); err != nil {
			return err
		}
	}
	if takeOver != nil {
		if err := r.takeOver(st, *takeOver, r.selfHost()); err != nil {
			return err
		}
	}
	if r.noAdopt {
		if olds, due, err := adoptOlds(r.root, f, r.home, nil); err != nil {
			return err
		} else if due {
			return r.claimUnadopted(f, olds)
		}
	} else if f, err = r.adoptOnOpen(st, f); err != nil {
		return err
	}
	if err := fleet.Check(r.root, f.ID, r.home); err != nil {
		if from, to, pending, perr := st.PendingMove(r.ctx()); perr == nil && pending && samePlace(r.home, to) {
			return fmt.Errorf("%w; a move from %s to %s is pending: run `hand fleet move --yes %s` here to finish it", err, from, to, to)
		}
		return err
	}
	r.fleet = f
	r.writePin(r.home)
	r.migrateLayout()
	return nil
}

func (r *runner) migrateLayout() {
	if r.migrated {
		return
	}
	r.migrated = true
	now := r.env.Now()
	failed := filepath.Join(r.home, "cache", ".migration-failed")
	fi, statErr := os.Stat(failed)
	if statErr == nil && now.Sub(fi.ModTime()) < 24*time.Hour {
		return
	}
	lines, err := fleet.Migrate(r.ctx(), r.root, r.fleet.ID, r.home, r.env.Environ(), now)
	for _, line := range lines {
		fmt.Fprintln(r.env.Stderr, "hand: migrated "+line)
	}
	switch {
	case err != nil:
		fmt.Fprintln(r.env.Stderr, "hand: layout migration: "+err.Error()+"; the next try is tomorrow, or run `hand init`")
		if fsx.MkdirBelow(r.home, filepath.Dir(failed), 0o700) == nil && os.WriteFile(failed, nil, 0o600) == nil {
			_ = os.Chtimes(failed, now, now)
		}
	case statErr == nil:
		_ = os.Remove(failed)
	}
}

var errHomeMoved = errors.New("this fleet's home moved or was copied")

func (r *runner) stillHome() error {
	vanished := func() error {
		_, err := os.Stat(r.dbPath())
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return fmt.Errorf("%w: %w: %w", state.ErrConflict, errHomeMoved, err)
		}
		return err
	}
	if err := vanished(); err != nil {
		return err
	}
	if err := fleet.Check(r.root, r.fleet.ID, r.home); err != nil {
		if verr := vanished(); verr != nil {
			return verr
		}
		if errors.Is(err, state.ErrConflict) {
			return fmt.Errorf("%w: %w", errHomeMoved, err)
		}
		return err
	}
	return nil
}

func cmdInit(r *runner, args []string) error {
	set := flags("init")
	name := set.String("name", "", "fleet name people see; default: the folder name")
	pos, err := parseArgs(set, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return usageError{fmt.Sprintf("init: want at most one folder, got %d", len(pos))}
	}
	if *name != "" {
		if err := state.ValidFleetName(*name); err != nil {
			return err
		}
	}
	dir := r.home
	if len(pos) == 1 {
		dir = pos[0]
	}
	if dir == "" {
		wd, err := r.getwd()
		if err != nil {
			return err
		}
		dir = wd
	}
	dir, err = canonical(dir)
	if err != nil {
		return err
	}
	root, err := fleet.Root(r.env.Getenv)
	if err != nil {
		return err
	}
	if err := refuseNesting(dir, root); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if r.home, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	if databaseGone(r.home) {
		if err := r.refuseEmptyFleet(); err != nil {
			return err
		}
	}
	ctx := r.ctx()
	_, statErr := os.Stat(r.dbPath())
	created := errors.Is(statErr, fs.ErrNotExist)
	if created {
		if err := fleet.RefuseBeside07(r.home); err != nil {
			return err
		}
	}
	var st *state.Store
	var f state.Fleet
	have := false
	if !created {
		takeOver, err := r.preflight()
		if err != nil {
			return err
		}
		if st, err = state.Open(r.dbPath(), r.env.Now); err != nil {
			return err
		}
		defer st.Close()
		if takeOver != nil {
			if err := r.takeOver(st, *takeOver, r.selfHost()); err != nil {
				return err
			}
		}
		switch f, err = st.Fleet(ctx); {
		case err == nil:
			have = true
		case !errors.Is(err, state.ErrNotFound):
			return err
		}
	}
	if !have {
		if err := r.refuseEmptyFleet(); err != nil {
			return err
		}
	}
	movedFrom := ""
	if have {
		if movedFrom, err = fleet.Moved(root, f.ID, r.home); err != nil {
			return err
		}
	}
	n := *name
	if !have && n == "" {
		n = filepath.Base(r.home)
		if err := state.ValidFleetName(n); err != nil {
			return fmt.Errorf("%w; pass --name", err)
		}
	}
	if err := fleet.Install(r.home, r.env.command()); err != nil {
		return err
	}
	if err := memory.Init(r.home); err != nil {
		return err
	}
	if _, err := harness.WriteStarterPolicy(r.home); err != nil {
		return err
	}
	if st == nil {
		if st, err = state.Open(r.dbPath(), r.env.Now); err != nil {
			return err
		}
		defer st.Close()
	}
	switch {
	case !have:
		if f, err = st.CreateFleet(ctx, n); err != nil {
			return err
		}
	case n != "" && n != f.Name:
		if f, err = st.RenameFleet(ctx, n); err != nil {
			return err
		}
	}
	if movedFrom != "" {
		if err := st.RebaseProjects(ctx, movedFrom); err != nil {
			return err
		}
	}
	skipped, left, err := repairWorktrees(ctx, st)
	if err != nil {
		return err
	}
	if _, err := fleet.Register(root, f.ID, r.home); err != nil {
		return err
	}
	r.dropCleanedLocks(ctx, st)
	r.writePin(r.home)
	var d toon.Doc
	d.Field("home", r.home)
	d.Field("fleet", f.Name)
	d.Field("id", f.ID)
	d.Bool("created", created)
	if movedFrom != "" {
		d.Field("moved_from", movedFrom)
	}
	d.Field("routing", filepath.Join(r.home, harness.PolicyFile))
	help := []string{"Write your durable preferences in " + filepath.Join(r.home, "memory", memory.OperatorFile),
		"Register a repository: `hand project add NAME ABSOLUTE_REPO_PATH`"}
	for _, name := range skipped {
		help = append(help, "Worktrees of project "+name+" were not repaired because its git settings changed; read them, run `hand project trust "+name+"`, then run `hand init` again")
	}
	for _, a := range left {
		ref := state.AttemptRef(a.ID)
		help = append(help, "Worktree "+a.Worktree+" of "+ref+" was not repaired because git cannot repair it; run `hand attempt clean "+ref+"`")
	}
	migrated, merr := fleet.Migrate(ctx, root, f.ID, r.home, r.env.Environ(), r.env.Now())
	r.migrated = true
	store := fleet.LuvusStore(r.home)
	for _, dir := range []string{fleet.Backups(r.home), fleet.ModelsCache(r.home)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if merr != nil {
		help = append(help, "Part of the layout migration failed: "+merr.Error())
	}
	switch pin, had, err := fleet.LoadPin(root, r.home); {
	case err != nil:
		help = append(help, "The Luvus pin is unusable: "+err.Error())
	case had:
		label := pin.Version + " (pinned)"
		if !within(pin.Path, store) {
			label = pin.Version + " (pinned, machine copy " + pin.Path + ")"
		}
		d.Field("luvus", label)
	default:
		bin, err := harness.LookPath("luvus", r.env.Getenv("PATH"))
		if err != nil {
			if pin, err = r.fetchLuvus(store); err != nil {
				help = append(help, "Install Luvus, then pin it: `hand luvus pin` (download failed: "+err.Error()+")")
				break
			}
			d.Field("luvus", "downloaded and pinned "+pin.Version+" ("+pin.Path+")")
			break
		}
		if pin, err = r.pinLuvus(store, bin); err != nil {
			help = append(help, "Luvus was not pinned ("+err.Error()+"); pin it with `hand luvus pin`")
			break
		}
		d.Field("luvus", "pinned "+pin.Version+" ("+pin.Path+")")
	}
	if len(migrated) > 0 {
		d.List("migrated", migrated)
	}
	if movedFrom != "" {
		help = append(help, "This home moved; the board follows the fleet by itself; remove any watch unit that names the old path (README, Autostart)")
	}
	d.Help(help...)
	return r.print(&d)
}

func refuseNesting(home, root string) error {
	if within(root, home) {
		return fmt.Errorf("%w: %s holds Hand's shared folder %s; make the fleet in a folder of its own", state.ErrConflict, home, root)
	}
	if within(home, root) {
		return fmt.Errorf("%w: %s is inside Hand's shared folder %s; make the fleet somewhere else", state.ErrConflict, home, root)
	}
	outer, err := findHome(filepath.Dir(home))
	if err != nil {
		return err
	}
	if outer != "" {
		return fmt.Errorf("%w: %s is inside the fleet at %s; make the fleet somewhere else", state.ErrConflict, home, outer)
	}
	return nil
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func repairWorktrees(ctx context.Context, st *state.Store) (skipped []string, left []state.Attempt, err error) {
	as, err := st.UncleanedAttempts(ctx)
	if err != nil {
		return nil, nil, err
	}
	var projects []state.Project
	byRepo := map[string][]state.Attempt{}
	for _, a := range as {
		if _, err := os.Stat(a.Worktree); err != nil {
			continue
		}
		t, err := st.Task(ctx, a.TaskID)
		if err != nil {
			return nil, nil, err
		}
		p, err := st.Project(ctx, t.Project)
		if err != nil {
			return nil, nil, err
		}
		if _, err := os.Stat(p.Repo); err != nil {
			continue
		}
		if _, seen := byRepo[p.Repo]; !seen {
			projects = append(projects, p)
		}
		byRepo[p.Repo] = append(byRepo[p.Repo], a)
	}
	for _, p := range projects {
		g, err := repoGit(ctx, st, p)
		var changed gitcfg.ChangedError
		if errors.As(err, &changed) {
			skipped = append(skipped, p.Name)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		repair := []string{"worktree", "repair"}
		for _, a := range byRepo[p.Repo] {
			lost, err := lostWorktree(ctx, g, a.Worktree)
			var busy gitcfg.BusyError
			if lost || errors.Is(err, state.ErrConflict) && !errors.As(err, &busy) {
				left = append(left, a)
				continue
			}
			if err != nil {
				return nil, nil, err
			}
			if _, err := os.Stat(filepath.Join(a.Worktree, ".git")); err == nil {
				repair = append(repair, a.Worktree)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return nil, nil, err
			}
		}
		if _, err := g.Git(ctx, repair...); err != nil {
			return nil, nil, err
		}
	}
	return skipped, left, nil
}
