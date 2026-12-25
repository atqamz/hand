package gitcfg

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/state"
)

const (
	header         = "v1\n"
	worktreeSuffix = " (worktree)"
	attributes     = ".git/info/attributes"
	shown          = 10
	worktreeLock   = "hand-worktrees.lock"
)

var WorktreeWait = time.Minute

var Listed = []string{
	"browser.*.cmd",
	"browser.*.path",
	"core.alternateRefsCommand",
	"core.askPass",
	"core.editor",
	"core.fsmonitor",
	"core.gitProxy",
	"core.hooksPath",
	"core.pager",
	"core.sshCommand",
	"credential.helper",
	"credential.*.helper",
	"diff.external",
	"diff.*.command",
	"diff.*.textconv",
	"difftool.*.cmd",
	"difftool.*.path",
	"filter.*.clean",
	"filter.*.process",
	"filter.*.smudge",
	"gc.recentObjectsHook",
	"gpg.program",
	"gpg.*.defaultKeyCommand",
	"gpg.*.program",
	"guitool.*.cmd",
	"help.browser",
	"hook.*.command",
	"hook.*.enabled",
	"hook.*.event",
	"imap.tunnel",
	"include.path",
	"includeIf.*.path",
	"instaweb.browser",
	"instaweb.httpd",
	"interactive.diffFilter",
	"lfs.customtransfer.*.args",
	"lfs.customtransfer.*.path",
	"lfs.standalonetransferagent",
	"man.*.cmd",
	"man.*.path",
	"merge.*.driver",
	"mergetool.*.cmd",
	"mergetool.*.path",
	"pager.*",
	"protocol.allow",
	"protocol.*.allow",
	"remote.*.proxy",
	"remote.*.receivepack",
	"remote.*.uploadpack",
	"remote.*.vcs",
	"sendemail.smtpServer",
	"sendemail.*.smtpServer",
	"sequence.editor",
	"submodule.*.update",
	"trailer.*.cmd",
	"trailer.*.command",
	"web.browser",
}

var whole = []string{
	attributes,
	"core.gitproxy",
	"core.sshcommand",
	"gc.recentobjectshook",
	"hook.*.enabled",
	"lfs.customtransfer.*.args",
	"protocol.*",
	"submodule.*.update",
}

var ownRepositoryOnly = map[string]string{
	"fetch":  "--no-recurse-submodules",
	"status": "--ignore-submodules=dirty",
}

var patterns = func() []string {
	out := make([]string, len(Listed))
	for i, p := range Listed {
		out[i] = strings.ToLower(p)
	}
	return out
}()

func listed(name string) bool { return matches(name, patterns) }

func matches(name string, patterns []string) bool {
	name = strings.ToLower(name)
	return slices.ContainsFunc(patterns, func(p string) bool {
		pre, post, star := strings.Cut(p, "*")
		if !star {
			return name == p
		}
		return len(name) >= len(pre)+len(post) && strings.HasPrefix(name, pre) && strings.HasSuffix(name, post)
	})
}

type Setting struct {
	Name   string
	Values []string
}

func (s Setting) hash() string {
	h := sha256.New()
	for _, v := range s.Values {
		fmt.Fprintf(h, "%d:%s", len(v), v)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type Settings []Setting

func attributesPath(ctx context.Context, dir string) (string, error) {
	return repoPath(ctx, dir, "--git-path", "info/attributes")
}

func CommonDir(ctx context.Context, dir string) (string, error) {
	return repoPath(ctx, dir, "--git-common-dir")
}

func repoPath(ctx context.Context, dir string, query ...string) (string, error) {
	path, err := run(ctx, dir, append([]string{"rev-parse"}, query...)...)
	if err != nil {
		return "", err
	}
	file := filepath.FromSlash(strings.TrimSpace(path))
	if !filepath.IsAbs(file) {
		file = filepath.Join(dir, file)
	}
	return file, nil
}

func Read(ctx context.Context, dir string) (Settings, error) {
	file, err := attributesPath(ctx, dir)
	if err != nil {
		return nil, err
	}
	return read(ctx, dir, file)
}

func read(ctx context.Context, dir, file string) (Settings, error) {
	out, err := run(ctx, dir, "config", "--list", "--show-scope", "--includes", "-z")
	if err != nil {
		return nil, err
	}
	found := map[string][]string{}
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		scope := fields[i]
		if scope != "local" && scope != "worktree" {
			continue
		}
		name, value, set := strings.Cut(fields[i+1], "\n")
		if !listed(name) {
			continue
		}
		if !set {
			value = "true"
		}
		if scope == "worktree" {
			name += worktreeSuffix
		}
		found[name] = append(found[name], value)
	}
	switch content, err := os.ReadFile(file); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case len(content) > 0:
		found[attributes] = strings.Split(strings.TrimRight(string(content), "\n"), "\n")
	}
	s := make(Settings, 0, len(found))
	for _, name := range slices.Sorted(maps.Keys(found)) {
		s = append(s, Setting{Name: name, Values: found[name]})
	}
	return s, nil
}

func (s Settings) Digest() string {
	var b strings.Builder
	b.WriteString(header)
	for _, e := range s {
		b.WriteString(e.hash() + " " + e.Name + "\n")
	}
	return b.String()
}

func (s Settings) Changed(recorded string, linked bool) []string {
	then := map[string]string{}
	if body, ok := strings.CutPrefix(recorded, header); ok {
		for line := range strings.SplitSeq(body, "\n") {
			if hash, name, ok := strings.Cut(line, " "); ok && !(linked && strings.HasSuffix(name, worktreeSuffix)) {
				then[name] = hash
			}
		}
	}
	changed := map[string]bool{}
	for _, e := range s {
		if then[e.Name] != e.hash() {
			changed[e.Name] = true
		}
		delete(then, e.Name)
	}
	for name := range then {
		changed[name] = true
	}
	return slices.Sorted(maps.Keys(changed))
}

func (s Settings) beyond(project Settings) []string {
	rest := map[string][]string{}
	for _, e := range project {
		if !strings.HasSuffix(e.Name, worktreeSuffix) {
			rest[e.Name] = e.Values
		}
	}
	names := map[string]bool{}
	for _, e := range s {
		if !within(e.Name, e.Values, rest[e.Name]) {
			names[e.Name] = true
		}
		delete(rest, e.Name)
	}
	for name, values := range rest {
		if !within(name, nil, values) {
			names[name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

func within(name string, some, all []string) bool {
	for _, v := range all {
		if len(some) > 0 && some[0] == v {
			some = some[1:]
		} else if v == "" || matches(name, whole) {
			return false
		}
	}
	return len(some) == 0
}

type Repo struct {
	Project    string
	Dir        string
	Recorded   string
	Linked     bool
	Home       string
	folder     string
	attributes string
	env        []string
	wait       time.Duration
}

func Open(ctx context.Context, project, dir, recorded string) (Repo, error) {
	file, err := attributesPath(ctx, dir)
	return Repo{Project: project, Dir: dir, Recorded: recorded, attributes: file, wait: WorktreeWait}, err
}

func (r Repo) In(dir string) Repo {
	r.folder, r.Dir, r.Linked = cmp.Or(r.folder, r.Dir), dir, true
	return r
}

func (r Repo) Over(tree, gitDir, index string) Repo {
	r.env = []string{"GIT_DIR=" + gitDir, "GIT_WORK_TREE=" + tree, "GIT_INDEX_FILE=" + index}
	return r
}

func (r Repo) Check(ctx context.Context) error {
	if r.Recorded == "" {
		return fmt.Errorf("%w: git settings of project %s are not recorded", state.ErrInvalid, r.Project)
	}
	now, err := r.settings(ctx)
	if err != nil {
		return err
	}
	names := now.Changed(r.Recorded, r.Linked)
	if len(names) > 0 && r.Linked {
		project := r
		project.Dir, project.Linked = r.folder, false
		base, err := project.settings(ctx)
		if err != nil {
			return err
		}
		if changed := base.Changed(r.Recorded, false); len(changed) > 0 {
			return project.refusal(changed)
		}
		names = now.beyond(base)
	}
	if len(names) == 0 {
		return nil
	}
	return r.refusal(names)
}

func (r Repo) settings(ctx context.Context) (Settings, error) {
	if r.attributes == "" || r.Linked {
		return Read(ctx, r.Dir)
	}
	return read(ctx, r.Dir, r.attributes)
}

type ChangedError struct{ msg string }

func (e ChangedError) Error() string { return state.ErrInvalid.Error() + ": " + e.msg }

func (e ChangedError) Unwrap() error { return state.ErrInvalid }

type BusyError struct{ msg string }

func (e BusyError) Error() string { return state.ErrConflict.Error() + ": " + e.msg }

func (e BusyError) Unwrap() error { return state.ErrConflict }

type NoRepoError struct{ msg string }

func (e NoRepoError) Error() string { return state.ErrInvalid.Error() + ": " + e.msg }

func (e NoRepoError) Unwrap() error { return state.ErrInvalid }

func Repository(ctx context.Context, dir string) error {
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return NoRepoError{"folder " + dir + " does not exist"}
	case err != nil:
		return err
	case !info.IsDir():
		return NoRepoError{dir + " is not a folder"}
	}
	_, err = runEnv(ctx, dir, []string{"LC_ALL=C"}, false, false, "rev-parse", "--git-dir")
	if err == nil {
		return nil
	}
	msg := err.Error()
	if !strings.Contains(msg, "not a git repository") &&
		!strings.Contains(msg, "gitfile does not point to a valid repository") &&
		!strings.Contains(msg, "invalid gitfile format") {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return NoRepoError{"folder " + dir + " is empty: no git repository is in it, or its disk is not mounted"}
	}
	return NoRepoError{dir + " is not a git repository"}
}

func Startable(ctx context.Context, dir string) error {
	refs, err := run(ctx, dir, "for-each-ref", "--count=1", "--format=%(refname)")
	if err != nil || refs != "" {
		return err
	}
	if _, err := run(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		return nil
	}
	if _, err := run(ctx, dir, "config", "--get", "remote.origin.url"); err == nil {
		return nil
	}
	return NoRepoError{dir + " is a git repository without a commit, so no worker can get a worktree from it; make a first commit"}
}

func (r Repo) refusal(names []string) error {
	quoted := make([]string, 0, shown+1)
	for _, name := range names[:min(len(names), shown)] {
		quoted = append(quoted, strconv.Quote(name))
	}
	if len(names) > shown {
		quoted = append(quoted, fmt.Sprintf("and %d more", len(names)-shown))
	}
	msg := fmt.Sprintf("git settings of project %s changed since Hand recorded them: %s; Hand ran nothing. ", r.Project, strings.Join(quoted, ", "))
	trust := "`hand project trust " + r.Project + "`"
	if r.Home != "" {
		trust = fmt.Sprintf("`hand --home \"%s\" project trust %s`", r.Home, r.Project)
	}
	if r.Linked {
		file := ""
		if slices.Contains(names, attributes) {
			file = fmt.Sprintf("; `%s` is a file, not a setting: `git -C \"%s\" rev-parse --git-path info/attributes` names the one the worktree reads", attributes, r.Dir)
		}
		return ChangedError{msg + fmt.Sprintf("The worktree \"%[1]s\" reads them differently from the project's folder \"%[2]s\", so %[3]s does not accept them: find their files with `git -C \"%[1]s\" --no-pager config --show-origin --get-all NAME` (NAME without `(worktree)`; no output means the worktree lacks the setting)%[4]s and remove what should not be there, or copy out what you need, delete the worktree's folder and run the command again", r.Dir, r.folder, trust, file)}
	}
	return ChangedError{msg + fmt.Sprintf("Read them in %s, then accept them with %s", r.Dir, trust)}
}

func (r Repo) Git(ctx context.Context, args ...string) (string, error) {
	if len(args) > 0 && (args[0] == "worktree" || args[0] == "branch") {
		unlock, err := r.lockWorktrees(ctx)
		if err != nil {
			return "", err
		}
		defer unlock()
	}
	if err := r.Check(ctx); err != nil {
		return "", err
	}
	if len(args) == 3 && args[0] == "worktree" && args[1] == "remove" {
		if _, err := os.Stat(args[2]); !errors.Is(err, fs.ErrNotExist) {
			if err := r.In(args[2]).Check(ctx); err != nil {
				return "", err
			}
		}
	}
	return runEnv(ctx, r.Dir, r.env, false, false, args...)
}

func (r Repo) AddWorktree(ctx context.Context, path string, args ...string) error {
	if _, err := r.Git(ctx, append([]string{"worktree", "add", "--no-checkout"}, args...)...); err != nil {
		return err
	}
	err := r.Check(ctx)
	if err == nil {
		env := []string{"GIT_DIR=" + filepath.Join(path, ".git"), "GIT_WORK_TREE=" + path}
		_, err = runEnv(ctx, path, env, false, false, "reset", "--hard", "--no-recurse-submodules")
	}
	if err != nil {
		rmErr := os.RemoveAll(path)
		_, gitErr := r.Git(context.WithoutCancel(ctx), "worktree", "remove", "--force", path)
		return errors.Join(err, rmErr, gitErr)
	}
	if err := r.Check(ctx); err != nil {
		return err
	}
	return r.postCheckout(ctx, path)
}

func (r Repo) postCheckout(ctx context.Context, tree string) error {
	version, err := run(ctx, r.Dir, "version")
	if err != nil {
		return err
	}
	var major, minor int
	if _, err := fmt.Sscanf(version, "git version %d.%d", &major, &minor); err != nil || major < 2 || major == 2 && minor < 54 {
		return nil
	}
	head, err := run(ctx, tree, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	head = strings.TrimSpace(head)
	_, err = run(ctx, tree, "hook", "run", "--ignore-missing", "post-checkout", "--", strings.Repeat("0", len(head)), head, "1")
	return err
}

func (r Repo) CommonPath(ctx context.Context, name string) (string, error) {
	common, err := repoPath(ctx, r.Dir, "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(common, name), nil
}

func (r Repo) lockWorktrees(ctx context.Context) (func(), error) {
	common, err := repoPath(ctx, r.Dir, "--git-common-dir")
	if err != nil {
		return nil, err
	}
	return lockFile(ctx, filepath.Join(common, worktreeLock), r.wait)
}

func lockFile(ctx context.Context, path string, wait time.Duration) (func(), error) {
	unlocked := func() {}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return unlocked, nil
	}
	deadline := time.Now().Add(wait)
	for {
		held, err := flock.Lock(f, false)
		if held {
			return func() { _ = flock.Release(f) }, nil
		}
		if err != nil {
			_ = f.Close()
			return unlocked, nil
		}
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, BusyError{fmt.Sprintf("waited %s for the lock %s, which another hand command holds while it changes or lists the worktrees of this repository; run the command again when that one ends", wait, path)}
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, fmt.Errorf("waiting for the lock %s: %w", path, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func Toplevel(ctx context.Context, dir string) (string, error) {
	return run(ctx, dir, "rev-parse", "--show-toplevel")
}

func run(ctx context.Context, dir string, args ...string) (string, error) {
	return runEnv(ctx, dir, nil, false, false, args...)
}

func runEnv(ctx context.Context, dir string, env []string, kill, hooks bool, args ...string) (string, error) {
	pre := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.longpaths=true", "-C", dir}
	if hooks {
		pre = pre[2:]
	}
	if len(args) > 0 && ownRepositoryOnly[args[0]] != "" {
		args = slices.Insert(slices.Clone(args), 1, ownRepositoryOnly[args[0]])
	}
	cmd := exec.CommandContext(ctx, "git", append(pre, args...)...)
	cmd.WaitDelay = time.Second
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	proc.NoWindow(cmd)
	if kill {
		proc.KillGroupOnCancel(cmd)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, bytes.TrimSpace(append(stderr.Bytes(), out...)))
	}
	return string(out), nil
}

func Run(ctx context.Context, dir string, args ...string) (string, error) {
	return runGit(ctx, dir, false, false, args...)
}

func RunBounded(ctx context.Context, dir string, limit time.Duration, args ...string) (string, error) {
	return bounded(ctx, dir, limit, false, args)
}

// RunBoundedHooks runs the user's own hooks, which RunBounded switches off; only for a commit or push of the user's work.
func RunBoundedHooks(ctx context.Context, dir string, limit time.Duration, args ...string) (string, error) {
	return bounded(ctx, dir, limit, true, args)
}

func bounded(ctx context.Context, dir string, limit time.Duration, hooks bool, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := runGit(ctx, dir, true, hooks, args...)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("%w (stopped at the %s limit)", err, limit)
	}
	return out, err
}

func runGit(ctx context.Context, dir string, kill, hooks bool, args ...string) (string, error) {
	env := []string{"GIT_TERMINAL_PROMPT=0"}
	if os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
		ssh := "ssh"
		if out, err := run(ctx, dir, "config", "--get", "core.sshCommand"); err == nil && strings.TrimSpace(out) != "" {
			ssh = strings.TrimSpace(out)
		}
		env = append(env, "GIT_SSH_COMMAND="+ssh+" -o BatchMode=yes")
	}
	return runEnv(ctx, dir, env, kill, hooks, args...)
}
