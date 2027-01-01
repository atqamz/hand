package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

const (
	runnerRunUsage     = "usage: hand runner run [--fleet ID]"
	runnerStatusUsage  = "usage: hand runner status"
	runnerProjectUsage = "usage: hand runner project add [--fleet ID] NAME PATH"
)

type joinedFleet struct {
	dir   string
	grant runnerpkg.Grant
}

func (r *runner) joinedFleets(only string) ([]joinedFleet, error) {
	root, err := fleet.Root(r.env.Getenv)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(root, "runner"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var out []joinedFleet
	for _, e := range entries {
		id := e.Name()
		if !state.FleetID.MatchString(id) || only != "" && id != only {
			continue
		}
		g, ok, err := runnerpkg.ReadGrant(runnerpkg.Dir(root, id))
		if err != nil {
			return nil, err
		}
		if ok && g.Fleet == id {
			out = append(out, joinedFleet{dir: runnerpkg.Dir(root, id), grant: g})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: this machine joined no such fleet; run `hand runner link` on the host, then `hand runner join LINK` here", state.ErrNotFound)
	}
	return out, nil
}

type runnerCache struct {
	env  Env
	dir  string
	home string
	warn io.Writer
}

func (r *runner) openCache(ctx context.Context, j joinedFleet) (*runnerCache, error) {
	c := &runnerCache{env: r.env, dir: j.dir, home: filepath.Join(j.dir, "home"), warn: r.env.Stderr}
	if err := os.MkdirAll(c.home, 0o700); err != nil {
		return nil, err
	}
	home, err := canonical(c.home)
	if err != nil {
		return nil, err
	}
	dir, err := canonical(c.dir)
	if err != nil {
		return nil, err
	}
	c.home, c.dir = home, dir
	if err := r.pinRefusal(c.home); err != nil {
		return nil, err
	}
	st, err := state.Open(filepath.Join(c.home, "hand.db"), r.env.Now)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	r.writePin(c.home)
	if err := st.InitCache(ctx, j.grant.Fleet, j.grant.FleetName); err != nil {
		return nil, err
	}
	if _, err := fleet.Register(c.dir, j.grant.Fleet, c.home); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *runnerCache) cli(out io.Writer) *runner {
	env := c.env
	env.Stdout, env.Stderr, env.Context, env.Board = out, c.warn, nil, false
	inherited := func(name string) bool { return name == "HAND_HOME" || name == "HAND_GENERATION" }
	env.Getenv = func(name string) string {
		if inherited(name) {
			return ""
		}
		return c.env.Getenv(name)
	}
	env.Environ = func() []string {
		return slices.DeleteFunc(slices.Clone(c.env.Environ()), func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return inherited(name)
		})
	}
	return &runner{env: env, home: c.home, root: c.dir, caller: "runner", fromHost: true}
}

func (c *runnerCache) signIns(fleetID string, log func(string)) (*board.MachineSignIns, *signIns) {
	r := c.cli(c.warn)
	terminals := newSignIns(r.env, r.caller, r.home, fleetID)
	terminals.r.root, terminals.remote = r.root, true
	m := board.NewMachineSignIns()
	m.Getenv, m.Logins, m.Start, m.Log = r.env.Getenv, r.logins, terminals.start, log
	return m, terminals
}

func (c *runnerCache) with(fn func(*state.Store) error) error {
	st, err := c.cli(io.Discard).store()
	if err != nil {
		return err
	}
	defer st.Close()
	return fn(st)
}

func (c *runnerCache) Items(ctx context.Context) (items []state.RunnerItem, err error) {
	err = c.with(func(st *state.Store) error {
		if err := st.Collect(ctx); err != nil {
			return err
		}
		var err error
		items, err = st.Outbox(ctx)
		return err
	})
	return items, err
}

var runnerWatchEvery = 30 * time.Second

func (c *runnerCache) watcher() (*watcher, error) {
	r := c.cli(io.Discard)
	st, err := r.store()
	if err != nil {
		return nil, err
	}
	w := newWatcher(r, st, runnerWatchEvery)
	w.workers = true
	return w, nil
}

func (c *runnerCache) watch(ctx context.Context, w *watcher) {
	defer w.pending.Wait()
	said := ""
	for ctx.Err() == nil {
		live, err := w.st.LiveAttempts(ctx)
		if err == nil && len(live) == 0 {
			select {
			case <-ctx.Done():
			case <-time.After(reconnectDelay):
			}
			continue
		}
		if err == nil {
			err = w.session(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		if text := err.Error(); text != said || !w.out.reached.IsZero() {
			said = text
			fmt.Fprintf(c.warn, "warning: the workers could not be checked: %v\n", err)
		}
		w.lost(ctx, err)
		w.retry(ctx)
	}
}

func (c *runnerCache) Trim(ctx context.Context, kept int64) error {
	return c.with(func(st *state.Store) error { return st.Trim(ctx, kept) })
}

func (c *runnerCache) Rebase(ctx context.Context, through int64) error {
	return c.with(func(st *state.Store) error { return st.Rebase(ctx, through) })
}

func (c *runnerCache) Order(ctx context.Context, o runnerpkg.OrderGiven) (result []byte, err error) {
	err = c.with(func(st *state.Store) error {
		done, fresh, err := st.ClaimOrder(ctx, o.ID, o.Created)
		if err != nil {
			return err
		}
		if done != "" {
			result = []byte(done)
			return nil
		}
		var ans runnerpkg.Answer
		var items []state.RunnerItem
		switch {
		case !fresh && o.Kind == "attempt.send":
			ans.Error = "the runner stopped while it sent this text, so it may or may not have arrived; check with `hand attempt read` before you send it again"
		case !fresh && (o.Kind == "accounts.add" || o.Kind == "accounts.remove"):
			ans.Error, ans.Unknown = "the runner stopped while it changed its accounts", true
		default:
			out, say, err := c.execute(ctx, o)
			ans.Output, items = out, say
			if err != nil {
				ans.Error = err.Error()
			}
		}
		if result, err = fitAnswer(ans); err != nil {
			return err
		}
		return st.FinishOrder(ctx, o.ID, string(result), items...)
	})
	return result, err
}

func fitAnswer(a runnerpkg.Answer) ([]byte, error) {
	for {
		b, err := json.Marshal(a)
		if err != nil || len(b) <= state.MaxOrderAnswer-len(`{"created_at":"2006-01-02T15:04:05.999999999Z","result":}`) {
			return b, err
		}
		long := &a.Output
		if len(a.Error) > len(a.Output) {
			long = &a.Error
		}
		cut := len(*long)/4 + 1
		for cut < len(*long) && !utf8.RuneStart((*long)[cut]) {
			cut++
		}
		*long = (*long)[cut:]
	}
}

func tooOld(given runnerpkg.OrderGiven) error {
	return fmt.Errorf("%w: this order was given %d hours ago and an order waits at most %d hours; it was not run, so give it again if it is still wanted", state.ErrConflict, int(given.Age.Hours()), int(runnerpkg.OrderExpiry.Hours()))
}

func (c *runnerCache) execute(ctx context.Context, given runnerpkg.OrderGiven) (string, []state.RunnerItem, error) {
	kind, body, stale := given.Kind, given.Body, given.Age > runnerpkg.OrderExpiry
	var out bytes.Buffer
	var items []state.RunnerItem
	r := c.cli(&out)
	var err error
	switch kind {
	case "ping":
		fmt.Fprintf(&out, "pong: hand %s\n", buildID())
	case "accounts.list", "accounts.add", "accounts.remove":
		if given.Age > runnerpkg.AccountsExpiry {
			err = fmt.Errorf("this took %d seconds to arrive and an order for the accounts is taken for %d; it was not run, so try again", int(given.Age.Seconds()), int(runnerpkg.AccountsExpiry.Seconds()))
			break
		}
		var answer string
		answer, err = board.MachineLogins{Getenv: r.env.Getenv, Logins: r.logins, SignOut: r.signOut}.Order(ctx, kind, body)
		out.WriteString(answer)
	case "attempt.start":
		items, err = c.start(ctx, r, given)
	case "attempt.read", "attempt.send", "attempt.stop", "attempt.clean":
		var o runnerpkg.AttemptOrder
		if err = json.Unmarshal(body, &o); err != nil {
			break
		}
		if items, err = c.endedAgain(ctx, r, kind, o); err != nil || items != nil {
			break
		}
		if stale && (kind == "attempt.read" || kind == "attempt.send" || kind == "attempt.clean" && o.Discard) {
			err = tooOld(given)
			break
		}
		ref := state.AttemptRef(o.Attempt)
		switch kind {
		case "attempt.read":
			err = cmdAttemptRead(r, []string{ref, "--lines", strconv.Itoa(max(o.Lines, 1))})
		case "attempt.send":
			err = cmdAttemptSend(r, []string{ref, "--text", o.Text})
		case "attempt.stop":
			err = cmdAttemptStop(r, []string{ref})
		default:
			args := []string{ref}
			if o.Discard {
				args = append(args, "--discard")
			}
			if o.KeepScratch {
				args = append(args, "--keep-scratch")
			}
			err = cmdAttemptClean(r, args)
		}
	default:
		err = fmt.Errorf("this runner does not take %s orders", kind)
	}
	return out.String(), items, err
}

func (c *runnerCache) endedAgain(ctx context.Context, r *runner, kind string, o runnerpkg.AttemptOrder) ([]state.RunnerItem, error) {
	if kind != "attempt.stop" && kind != "attempt.clean" {
		return nil, nil
	}
	if o.StartCreatedAt == "" {
		return nil, fmt.Errorf("%w: an older hand gave this order, so it was not run; give it again", state.ErrConflict)
	}
	st, err := r.store()
	if err != nil {
		return nil, err
	}
	defer st.Close()
	id := o.Attempt
	a, err := st.Attempt(ctx, id)
	var other state.Attempt
	if err == nil {
		started, serr := st.ClaimedStart(ctx, id)
		if serr != nil {
			return nil, serr
		}
		if started != o.StartCreatedAt {
			other, err = a, state.ErrNotFound
		}
	}
	var d toon.Doc
	var items []state.RunnerItem
	switch {
	case other.ID != 0 && kind == "attempt.stop":
		a = state.Attempt{ID: id, Status: state.AttemptFailed, Reason: "this runner never started it"}
	case errors.Is(err, state.ErrNotFound) && kind == "attempt.stop":
		a = state.Attempt{ID: id, Status: state.AttemptInterrupted, Reason: "this runner has no record of the attempt"}
	case errors.Is(err, state.ErrNotFound):
		d.Field("cleaned", state.AttemptRef(id))
		if other.ID == 0 {
			c.dropAttached(id)
			d.Help("this runner has no record of the attempt, so there was no worktree here to remove")
		}
		items = []state.RunnerItem{{Kind: "cleaned", Attempt: id}}
	case err != nil:
		return nil, err
	case kind == "attempt.stop" && a.Live(), kind == "attempt.clean" && a.CleanedAt == "":
		return nil, nil
	}
	if items == nil {
		items = []state.RunnerItem{{Kind: "ended", Attempt: id, Status: a.Status, Detail: a.Reason}}
		if a.CleanedAt != "" {
			items = append(items, state.RunnerItem{Kind: "cleaned", Attempt: id})
		}
		d.Field("attempt", state.AttemptRef(id))
		d.Field("status", a.Status)
		d.Field("reason", a.Reason)
	}
	for i := range items {
		items[i].StartCreatedAt = o.StartCreatedAt
	}
	if other.ID != 0 {
		ref := state.AttemptRef(id)
		hand := "`hand --home " + toon.ShellQuote(c.home) + " attempt "
		help := []string{"this runner's " + ref + " is another attempt, from before the host's database was restored; nothing of it was touched"}
		if other.CleanedAt == "" {
			help = append(help, "its worktree is still on this runner: "+other.Worktree, "to remove it, run on this runner "+hand+"stop "+ref+"` if its worker still runs, then "+hand+"clean "+ref+"`")
		}
		d.Help(help...)
	}
	return items, r.print(&d)
}

func (c *runnerCache) start(ctx context.Context, r *runner, given runnerpkg.OrderGiven) ([]state.RunnerItem, error) {
	var o runnerpkg.StartOrder
	if err := json.Unmarshal(given.Body, &o); err != nil || o.Attempt < 1 || o.Task < 1 {
		return nil, fmt.Errorf("%w: the start order cannot be read", state.ErrInvalid)
	}
	st, err := r.store()
	if err != nil {
		return nil, err
	}
	defer st.Close()
	refused := func(why error) ([]state.RunnerItem, error) {
		return []state.RunnerItem{{Kind: "ended", Attempt: o.Attempt, Status: state.AttemptFailed, Detail: why.Error(), StartCreatedAt: given.Created}}, why
	}
	mine, err := st.ClaimStart(ctx, o.Attempt, given.Created)
	if err != nil {
		return nil, err
	}
	if !mine {
		ref := state.AttemptRef(o.Attempt)
		return refused(fmt.Errorf("%w: this runner already has another attempt %s, from before the host's database was restored; nothing was started, so start the task again; a worker of the old %s goes on until you run `hand --home %s attempt stop %s` on this runner", state.ErrConflict, ref, ref, toon.ShellQuote(c.home), ref))
	}
	have, err := st.Attempt(ctx, o.Attempt)
	if err == nil {
		var d toon.Doc
		d.Field("status", have.Status)
		if have.Status == state.AttemptFailed {
			return nil, errors.Join(r.print(&d), errors.New(have.Reason))
		}
		return nil, r.print(&d)
	}
	if !errors.Is(err, state.ErrNotFound) {
		return nil, err
	}
	if given.Age > runnerpkg.OrderExpiry {
		c.dropAttached(o.Attempt)
		return refused(tooOld(given))
	}
	if given.Refuse != "" {
		err = errors.New(given.Refuse)
	} else if err = c.launch(ctx, r, st, o); err == nil {
		return nil, nil
	}
	if _, gone := st.Attempt(ctx, o.Attempt); errors.Is(gone, state.ErrNotFound) {
		c.dropAttached(o.Attempt)
		return refused(err)
	}
	return nil, err
}

func (c *runnerCache) dropAttached(attempt int64) {
	if err := dropAttached(c.home, attempt); err != nil {
		fmt.Fprintf(c.warn, "warning: the attached files of %s are still on this runner: %v\n", state.AttemptRef(attempt), err)
	}
}

func (c *runnerCache) launch(ctx context.Context, r *runner, st *state.Store, o runnerpkg.StartOrder) error {
	project, err := st.Project(ctx, o.Project)
	if errors.Is(err, state.ErrNotFound) {
		return fmt.Errorf("%w: this runner has no project %q; run `hand runner project add NAME PATH` on it", state.ErrNotFound, o.Project)
	}
	if err != nil {
		return err
	}
	g, err := repoGit(ctx, st, project)
	if err != nil {
		return err
	}
	remote, err := g.Git(ctx, "remote", "get-url", "origin")
	if have := runnerpkg.Origin(remote); err != nil || have == "" || have != o.Origin {
		return fmt.Errorf("%w: the origin of project %s here is %q and on the host %q; they must be the same repository", state.ErrConflict, project.Name, have, o.Origin)
	}
	live, err := st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	for _, a := range live {
		if a.TaskID == o.Task {
			ref := state.AttemptRef(a.ID)
			return fmt.Errorf("%w: task %s already has live attempt %s on this runner; run `hand --home %s attempt stop %s` there", state.ErrConflict, state.TaskRef(o.Task), ref, toon.ShellQuote(c.home), ref)
		}
	}
	if err := st.PutTask(ctx, state.Task{ID: o.Task, Project: project.Name, Title: o.Title, Goal: o.Goal}); err != nil {
		return err
	}
	spec := harness.Spec{Harness: o.Harness, Model: o.Model, Effort: o.Effort}
	bin, err := harnessBin(r, spec)
	if err != nil {
		return err
	}
	account, folder, err := r.runnerAccount(ctx, o.Harness, o.Account)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := makeFileFolders(c.home, o.Task); err != nil {
		return err
	}
	attached, err := attachedHere(c.home, o.Attempt, o.Continues, o.Files)
	if err != nil {
		return err
	}
	text := o.Brief + attached + filesNote(c.home, o.Task) + ReportFooter(exe)
	if err := harness.CheckPrompt(spec.Harness, text); err != nil {
		return err
	}
	return r.withAttempts(func(ctx context.Context, st *state.Store, cl luvus.Client) error {
		var start, warning string
		if o.Continues == 0 {
			start, warning = defaultBase(ctx, g, r.env.Now)
		} else {
			prev, err := c.continued(ctx, st, o)
			if err != nil {
				return err
			}
			freeBranch(ctx, st, g, prev)
			if warning, err = continuedBranch(ctx, g, prev.Branch); err != nil {
				return err
			}
			if warning != "" {
				text = "Note from Hand about this worktree: " + warning + "\n\n" + text
				if err := harness.CheckPrompt(spec.Harness, text); err != nil {
					return err
				}
			}
		}
		a, err := r.launchWorker(ctx, st, cl, state.AttemptSpec{ID: o.Attempt, TaskID: o.Task, Harness: spec.Harness, Model: spec.Model, Effort: spec.Effort, Account: account, Continues: o.Continues,
			ArgvFor: func(worktree string) ([]string, error) { return harness.Argv(bin, spec, text, worktree, "") }}, g, start, exe, folder, 0, false)
		if err != nil {
			return err
		}
		var d toon.Doc
		d.Field("status", a.Status)
		d.Field("branch", a.Branch)
		if warning != "" {
			d.Field("warning", warning)
		}
		fields, _, err := r.afterStart(ctx, st, cl, a, project.Repo)
		if err != nil {
			return err
		}
		for _, f := range fields {
			d.Field(f[0], f[1])
		}
		r.fieldWarn(&d)
		return r.print(&d)
	})
}

func (c *runnerCache) continued(ctx context.Context, st *state.Store, o runnerpkg.StartOrder) (state.Attempt, error) {
	ref := state.AttemptRef(o.Continues)
	if o.Continues < 1 || o.Continues == o.Attempt || o.ContinuesCreatedAt == "" {
		return state.Attempt{}, fmt.Errorf("%w: the start order does not say which attempt it continues; start a fresh attempt", state.ErrInvalid)
	}
	prev, err := st.Attempt(ctx, o.Continues)
	if errors.Is(err, state.ErrNotFound) {
		return prev, fmt.Errorf("%w: this runner has no record of attempt %s, so it has no branch to continue; start a fresh attempt", state.ErrConflict, ref)
	}
	if err != nil {
		return prev, err
	}
	started, err := st.ClaimedStart(ctx, o.Continues)
	if err == nil && started != o.ContinuesCreatedAt {
		err = fmt.Errorf("%w: this runner's %s is another attempt, from before the host's database was restored; start a fresh attempt", state.ErrConflict, ref)
	}
	return prev, err
}

func continuedBranch(ctx context.Context, g gitcfg.Repo, branch string) (warning string, err error) {
	local, remote := "refs/heads/"+branch, "refs/remotes/origin/"+branch
	_, missing := g.Git(ctx, "rev-parse", "--verify", "--quiet", local)
	fctx, cancel := context.WithTimeout(ctx, fetchWait)
	defer cancel()
	pushed, err := g.Git(fctx, "ls-remote", "--heads", "origin", local)
	if err == nil && strings.TrimSpace(pushed) != "" {
		_, err = g.Git(fctx, "fetch", "--refmap=", "origin", "+"+local+":"+remote)
	}
	switch {
	case err != nil && missing != nil:
		return "", fmt.Errorf("%w: branch %s is not on this runner, and origin did not give it (%s); start again when the runner can reach origin", state.ErrConflict, branch, strings.Join(strings.Fields(err.Error()), " "))
	case err != nil:
		return "origin did not answer, so branch " + branch + " is as this machine had it, and origin may hold newer commits. Run `git fetch origin` before you push.", nil
	case strings.TrimSpace(pushed) == "" && missing != nil:
		return "", fmt.Errorf("%w: branch %s is neither on this runner nor on origin; start a fresh attempt", state.ErrConflict, branch)
	case strings.TrimSpace(pushed) == "":
		return "", nil
	case missing == nil:
		counts, err := g.Git(ctx, "rev-list", "--left-right", "--count", local+"..."+remote)
		if err != nil {
			return "", err
		}
		here, there, _ := strings.Cut(strings.TrimSpace(counts), "\t")
		if there == "0" {
			return "", nil
		}
		if here != "0" {
			return fmt.Sprintf("branch %s went apart: commits only on this machine: %s, commits only on origin: %s. This worktree has this machine's, and nothing was changed on either side. Bring the two together before you push, and do not force push over commits you have not read.", branch, here, there), nil
		}
	}
	if _, err = g.Git(ctx, "fetch", ".", remote+":"+local); err != nil {
		return "", fmt.Errorf("%w: branch %s could not be moved forward to origin's (%s); if a folder on this runner has it checked out, switch that folder to another branch, then start again", state.ErrConflict, branch, strings.Join(strings.Fields(err.Error()), " "))
	}
	return "", nil
}

func (r *runner) runnerAccount(ctx context.Context, harnessName, name string) (string, string, error) {
	if name == "" {
		if harness.AccountVar(harnessName) == "" {
			return "", "", nil
		}
		return state.DefaultAccount, "", nil
	}
	label := state.AccountLabel(harnessName, name)
	a, err := findAccount(r.env.Getenv, harnessName, name)
	if err != nil {
		return "", "", fmt.Errorf("%w: attempt start: this runner's accounts.json cannot give %s; run `hand account` there", state.ErrInvalid, label)
	}
	switch r.accountState(ctx, a).state {
	case accountNoFolder, accountSignedOut:
		return "", "", fmt.Errorf("%w: attempt start: %s is not signed in on this runner; run `hand account` there", state.ErrConflict, label)
	case accountUnknown:
		r.warn("could not check the sign-in of " + label + " on this runner")
	}
	return a.Name, a.Folder, nil
}

func cmdRunnerRun(r *runner, args []string) error {
	set := flags("runner run")
	only := set.String("fleet", "", "serve only the joined fleet with this id")
	if err := set.Parse(args); err != nil {
		return helpOr(set, err, usageError{fmt.Sprintf("runner run: %v; %s", err, runnerRunUsage)})
	}
	if set.NArg() > 0 {
		return usageError{runnerRunUsage}
	}
	joined, err := r.joinedFleets(*only)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(r.ctx(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dial := runnerDial
	if dial == nil {
		dial = runnerpkg.SidecarDialer(sidecar.Resolve(selfPath(), r.env.Getenv("PATH")))
	}
	out := &lockedWriter{w: r.env.Stderr}
	var agents []*runnerpkg.Agent
	var caches []*runnerCache
	var watchers []*watcher
	var locks []*os.File
	var channels []*board.MachineSignIns
	var programs []*signIns
	for _, j := range joined {
		cache, err := r.openCache(ctx, j)
		if err != nil {
			return err
		}
		cache.warn = out
		lock, err := os.OpenFile(filepath.Join(cache.dir, "run.lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return err
		}
		defer flock.Release(lock)
		held, err := flock.Lock(lock, false)
		if err != nil {
			return err
		}
		if !held {
			return fmt.Errorf("%w: another `hand runner run` already serves fleet %s", state.ErrConflict, j.grant.Fleet)
		}
		w, err := cache.watcher()
		if err != nil {
			return err
		}
		defer w.st.Close()
		name := j.grant.FleetName
		locks, caches, watchers = append(locks, lock), append(caches, cache), append(watchers, w)
		log := func(line string) {
			fmt.Fprintf(out, "%s %s: %s\n", time.Now().UTC().Format(time.RFC3339), name, terminalSafe(line))
		}
		channel, terminals := cache.signIns(j.grant.Fleet, log)
		a := &runnerpkg.Agent{Grant: j.grant, KeyDir: filepath.Join(cache.dir, "key"), Version: buildID(), Dial: dial, Work: cache, Report: runnerReport,
			Note: func(link, detail string) {
				if err := runnerpkg.NoteLinkState(cache.dir, link, detail, r.env.Now()); err != nil {
					fmt.Fprintf(out, "warning: the connection state could not be kept: %v\n", err)
				}
			},
			Log: log, SignIn: channel.Notice}
		channel.Post = a.Post
		agents, channels, programs = append(agents, a), append(channels, channel), append(programs, terminals)
	}
	var wg sync.WaitGroup
	gone := make([]error, len(agents))
	for i, a := range agents {
		wg.Go(func() {
			watched, stop := context.WithCancel(ctx)
			var watch sync.WaitGroup
			watch.Go(func() { caches[i].watch(watched, watchers[i]) })
			programs[i].sweep()
			watch.Go(func() { channels[i].Run(watched) })
			err := a.Run(ctx)
			stop()
			watch.Wait()
			if err := programs[i].Close(); err != nil {
				fmt.Fprintf(out, "warning: a sign-in could not be closed: %v\n", err)
			}
			if err != nil {
				_ = flock.Release(locks[i])
				gone[i] = fmt.Errorf("%w: fleet %s no longer takes this runner: %v; `hand runner status` shows what is left here", state.ErrConflict, a.Grant.FleetName, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(gone...)
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func cmdRunnerProject(r *runner, args []string) error {
	return sub(r, args, "runner project", map[string]handler{"add": cmdRunnerProjectAdd})
}

func cmdRunnerProjectAdd(r *runner, args []string) error {
	set := flags("runner project add")
	only := set.String("fleet", "", "add the project to the joined fleet with this id only")
	pos, err := parse(set, args, 2)
	if err != nil {
		return helpOr(set, err, usageError{fmt.Sprintf("runner project add: %v; %s", err, runnerProjectUsage)})
	}
	if len(pos) != 2 {
		return usageError{runnerProjectUsage}
	}
	name := pos[0]
	if !state.ValidProjectName(name) {
		return usageError{"runner project add: a name is letters, digits, dots, dashes or underscores, as the host's project is named"}
	}
	repo, err := filepath.Abs(pos[1])
	if err != nil {
		return err
	}
	ctx := r.ctx()
	now, err := gitcfg.Read(ctx, repo)
	if err != nil {
		return err
	}
	g, err := gitcfg.Open(ctx, name, repo, now.Digest())
	if err != nil {
		return err
	}
	remote, err := g.Git(ctx, "remote", "get-url", "origin")
	origin := runnerpkg.Origin(remote)
	if err != nil || origin == "" {
		return fmt.Errorf("%w: %s has no origin remote, so no order can be checked against it", state.ErrInvalid, repo)
	}
	joined, err := r.joinedFleets(*only)
	if err != nil {
		return err
	}
	var fleets []string
	for _, j := range joined {
		cache, err := r.openCache(ctx, j)
		if err != nil {
			return err
		}
		if err := cache.with(func(st *state.Store) error { return st.PutProject(ctx, name, repo, now.Digest()) }); err != nil {
			return err
		}
		fleets = append(fleets, j.grant.Fleet)
	}
	var d toon.Doc
	d.Field("project", name)
	d.Field("repo", repo)
	d.Field("origin", origin)
	d.Field("fleets", strings.Join(fleets, " "))
	return r.print(&d)
}

func cmdRunnerStatus(r *runner, args []string) error {
	set := flags("runner status")
	if err := set.Parse(args); err != nil {
		return helpOr(set, err, usageError{fmt.Sprintf("runner status: %v; %s", err, runnerStatusUsage)})
	}
	if set.NArg() > 0 {
		return usageError{runnerStatusUsage}
	}
	joined, err := r.joinedFleets("")
	if err != nil {
		return err
	}
	ctx := r.ctx()
	var fleets, projects, attempts [][]string
	var help []string
	for _, j := range joined {
		serving, err := flock.Held(filepath.Join(j.dir, "run.lock"))
		if err != nil {
			return err
		}
		link, err := runnerLink(j.dir, serving)
		if err != nil {
			return err
		}
		var since, queued, unsent, broken string
		if !link.Since.IsZero() {
			since = link.Since.UTC().Format(time.RFC3339)
		}
		if link.Link == runnerpkg.LinkRemoved || link.Link == runnerpkg.LinkNeedsUpdate {
			help = append(help, "fleet "+j.grant.Fleet+": "+printable(link.Detail))
		}
		read := func() error {
			cache, err := r.openCache(ctx, j)
			if err != nil {
				return err
			}
			return cache.with(func(st *state.Store) error {
				have, err := st.Projects(ctx)
				if err != nil {
					return err
				}
				for _, p := range have {
					projects = append(projects, []string{j.grant.Fleet, p.Name, p.Repo})
				}
				live, err := st.LiveAttempts(ctx)
				if err != nil {
					return err
				}
				for _, a := range live {
					attempts = append(attempts, []string{j.grant.Fleet, state.AttemptRef(a.ID), a.Status, a.Harness})
					if link.Link == runnerpkg.LinkRemoved {
						help = append(help, "its worker "+state.AttemptRef(a.ID)+" was not stopped here: `hand --home "+toon.ShellQuote(cache.home)+" attempt stop "+state.AttemptRef(a.ID)+"`")
					}
				}
				items, err := st.Outbox(ctx)
				if err != nil {
					return err
				}
				queued = strconv.Itoa(len(items))
				files, err := st.WaitingFiles(ctx, 0)
				unsent = strconv.Itoa(len(files))
				return err
			})
		}
		if err := read(); err != nil {
			broken = printable(err.Error())
		}
		fleets = append(fleets, []string{j.grant.Fleet, j.grant.FleetName, j.grant.Name, j.grant.Host, strconv.FormatBool(serving), queued, unsent, link.Link, since, broken})
	}
	var d toon.Doc
	d.Rows("fleets", []string{"fleet", "fleet_name", "runner", "host", "serving", "queued", "files", "link", "since", "error"}, fleets)
	d.Rows("projects", []string{"fleet", "name", "repo"}, projects)
	d.Rows("attempts", []string{"fleet", "attempt", "status", "harness"}, attempts)
	if len(projects) == 0 && !slices.ContainsFunc(fleets, func(f []string) bool { return f[len(f)-1] != "" }) {
		help = append(help, "add a checkout the host may use: `hand runner project add NAME PATH`")
	}
	d.Help(help...)
	return r.print(&d)
}

func runnerLink(dir string, serving bool) (runnerpkg.LinkState, error) {
	link, known, err := runnerpkg.ReadLinkState(dir)
	if err != nil {
		return runnerpkg.LinkState{}, err
	}
	switch {
	case known && (link.Link == runnerpkg.LinkRemoved || link.Link == runnerpkg.LinkNeedsUpdate):
		return link, nil
	case !serving:
		return runnerpkg.LinkState{Link: "not running"}, nil
	case !known:
		return runnerpkg.LinkState{Link: runnerpkg.LinkWaiting}, nil
	}
	return link, nil
}
