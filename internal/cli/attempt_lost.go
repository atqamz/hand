package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/state"
)

func ownFolder(dir string) (fs.FileInfo, error) {
	info, err := os.Lstat(dir)
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("%w: worktree %s is not the folder Hand made but a link or a file; Hand removes nothing through it, remove it yourself", state.ErrConflict, dir)
	}
	return info, err
}

func sameAttempt(a, b string) bool {
	return filepath.Base(a) == filepath.Base(b) && filepath.Base(filepath.Dir(a)) == filepath.Base(filepath.Dir(b))
}

func anotherAttempt(folder, dir string) bool {
	return worktreeName.MatchString(filepath.Base(folder)) && state.FleetID.MatchString(filepath.Base(filepath.Dir(folder))) && !sameAttempt(folder, dir)
}

type goneWorktree struct{ path, detached string }

func goneWorktrees(ctx context.Context, g gitcfg.Repo, dir, branch string) ([]goneWorktree, error) {
	list, err := g.Git(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var gone []goneWorktree
	for entry := range strings.SplitSeq(list, "\n\n") {
		lines := strings.Split(strings.TrimSpace(entry), "\n")
		path, ok := strings.CutPrefix(lines[0], "worktree ")
		if !ok || strings.Contains(entry, "\nlocked") {
			continue
		}
		name := filepath.Base(path)
		onBranch := slices.Contains(lines, "branch refs/heads/"+branch) && (name == filepath.Base(dir) || !worktreeName.MatchString(name))
		if !sameAttempt(path, dir) && !onBranch {
			continue
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		w := goneWorktree{path: path}
		if slices.Contains(lines, "detached") {
			for _, line := range lines {
				if head, ok := strings.CutPrefix(line, "HEAD "); ok {
					w.detached = head
				}
			}
		}
		gone = append(gone, w)
	}
	return gone, nil
}

func unreachable(ctx context.Context, g gitcfg.Repo, gone []goneWorktree) (head, count string, err error) {
	for _, w := range gone {
		if w.detached == "" {
			continue
		}
		n, err := g.Git(ctx, "rev-list", "--count", w.detached, "--not", "--branches", "--tags", "--remotes")
		if err != nil {
			return "", "", err
		}
		if n = strings.TrimSpace(n); n != "0" {
			return w.detached, n, nil
		}
	}
	return "", "", nil
}

func forgetWorktree(ctx context.Context, g gitcfg.Repo, dir, branch string, discard bool) error {
	gone, err := goneWorktrees(ctx, g, dir, branch)
	if err != nil {
		return err
	}
	if !discard {
		head, n, err := unreachable(ctx, g, gone)
		if err != nil {
			return err
		}
		if n != "" {
			return fmt.Errorf("%w: worktree %s is missing and git's record of it holds %s commit(s) on no branch, tag or remote, up to %s; they would be lost, pass --discard", state.ErrConflict, dir, n, head)
		}
	}
	for _, w := range gone {
		if _, err := g.Git(ctx, "worktree", "remove", w.path); err != nil {
			return err
		}
	}
	return nil
}

// git worktree remove forgets a worktree even when it cannot delete the folder.
func lostWorktree(ctx context.Context, g gitcfg.Repo, dir string) (bool, error) {
	here, err := ownFolder(dir)
	if err != nil {
		return false, err
	}
	list, err := g.Git(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	listed := false
	for _, line := range strings.Split(list, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			if known, err := os.Stat(path); err == nil && os.SameFile(here, known) {
				if anotherAttempt(path, dir) {
					return false, fmt.Errorf("%w: worktree %s leads through a link to %s, the worktree of another attempt; Hand removes nothing through it, fix the link yourself", state.ErrConflict, dir, path)
				}
				listed = true
			}
		}
	}
	if listed {
		return false, nil
	}
	common, err := g.Git(ctx, "rev-parse", "--git-common-dir")
	if err != nil {
		return false, err
	}
	records := filepath.Join(resolve(g.Dir, strings.TrimSpace(common)), "worktrees")
	switch link, err := os.ReadFile(filepath.Join(dir, ".git")); {
	case errors.Is(err, fs.ErrNotExist):
		name := filepath.Base(dir)
		if noRecord(filepath.Join(records, name), dir) {
			return true, nil
		}
		return false, fmt.Errorf("%w: worktree %s has no .git file and git still has a record named %s; copy what you need out of it, delete the folder, then clean it again", state.ErrConflict, dir, name)
	case err != nil:
		return false, nil
	default:
		target, ok := strings.CutPrefix(strings.TrimSpace(string(link)), "gitdir: ")
		if !ok {
			return false, nil
		}
		target = resolve(dir, target)
		record := filepath.Join(records, filepath.Base(target))
		linked, err := os.Stat(target)
		if errors.Is(err, fs.ErrNotExist) {
			return noRecord(record, dir), nil
		}
		ours, oursErr := os.Stat(record)
		named, ok := recordFolder(record)
		return err == nil && oursErr == nil && os.SameFile(linked, ours) && ok && anotherAttempt(named, dir), nil
	}
}

func recordFolder(record string) (string, bool) {
	gitdir, err := os.ReadFile(filepath.Join(record, "gitdir"))
	if err != nil {
		return "", false
	}
	return filepath.Dir(resolve(record, strings.TrimSpace(string(gitdir)))), true
}

// A move can break both links while git keeps the record; a record naming another folder that exists is that folder's.
func noRecord(record, dir string) bool {
	if _, err := os.Stat(record); errors.Is(err, fs.ErrNotExist) {
		return true
	}
	named, ok := recordFolder(record)
	if !ok {
		return false
	}
	if anotherAttempt(named, dir) {
		return true
	}
	_, err := os.Stat(named)
	return err == nil
}

func resolve(base, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(base, path)
}

type checkout struct {
	gitcfg.Repo
	own   gitcfg.Repo
	dir   string
	head  string
	lost  string
	index string
}

func openCheckout(ctx context.Context, g gitcfg.Repo, dir, branch string, lost bool) (checkout, error) {
	if !lost {
		return checkout{Repo: g.In(dir), dir: dir, head: "HEAD"}, nil
	}
	gitDir, err := g.Git(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return checkout{}, err
	}
	tmp, err := os.MkdirTemp("", "hand-index-*")
	if err != nil {
		return checkout{}, err
	}
	co := checkout{Repo: g.Over(dir, strings.TrimSpace(gitDir), filepath.Join(tmp, "index")), own: g.In(dir), dir: dir, head: branch, lost: dir, index: tmp}
	if _, err := co.Git(ctx, "read-tree", branch); err != nil {
		co.close()
		return checkout{}, fmt.Errorf("worktree %s is left from a removal that failed and cannot be compared with branch %s; copy what you need out of it, then pass --discard: %w", dir, branch, err)
	}
	return co, nil
}

func (c checkout) close() {
	if c.index != "" {
		_ = os.RemoveAll(c.index)
	}
}

func (c checkout) changes(ctx context.Context) (changed, held []string, err error) {
	args := []string{"status", "--porcelain", "--untracked-files=all"}
	if c.lost != "" {
		args = append(args, "--no-renames")
	}
	out, err := c.Git(ctx, args...)
	if err != nil {
		return nil, nil, err
	}
	lines := strings.FieldsFunc(out, func(r rune) bool { return r == '\n' })
	if c.lost == "" {
		held, err = c.unseen(ctx, nil)
		return lines, held, err
	}
	kept := []string{}
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "??"):
			kept = append(kept, line)
		case line[1] != ' ' && line[1] != 'D':
			kept = append(kept, " "+line[1:])
		}
	}
	known, err := c.known(ctx, kept)
	if err != nil {
		return nil, nil, err
	}
	unseen, err := c.unseen(ctx, known)
	return append(kept, unseen...), nil, err
}

func (c checkout) known(ctx context.Context, status []string) (map[string]bool, error) {
	known := map[string]bool{".git": true}
	for _, args := range [][]string{{"ls-files", "-z"}, {"ls-files", "-z", "--others", "--ignored", "--exclude-standard"}} {
		out, err := c.Git(ctx, args...)
		if err != nil {
			return nil, err
		}
		for name := range strings.SplitSeq(out, "\x00") {
			known[name] = true
		}
	}
	link, _ := os.ReadFile(filepath.Join(c.dir, ".git"))
	record, linked := strings.CutPrefix(strings.TrimSpace(string(link)), "gitdir: ")
	if _, err := os.Stat(resolve(c.dir, record)); linked && !errors.Is(err, fs.ErrNotExist) {
		out, err := c.own.Git(ctx, "ls-files", "-z")
		if err != nil {
			return nil, err
		}
		tracked, err := c.Git(ctx, "ls-files", "-z")
		if err != nil {
			return nil, err
		}
		branch := strings.Split(tracked, "\x00")
		for name := range strings.SplitSeq(out, "\x00") {
			if !slices.Contains(branch, name) {
				delete(known, name)
			}
		}
	}
	for _, line := range status {
		known[line[3:]] = true
	}
	return known, nil
}

// git status says nothing of a file in a submodule folder, in a nested .git or in a folder it cannot open.
func (c checkout) unseen(ctx context.Context, known map[string]bool) ([]string, error) {
	var found []string
	err := filepath.WalkDir(c.dir, func(file string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(c.dir, file)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		switch {
		case d.Name() == "HEAD" && name != "HEAD" && !d.IsDir() && bareRepository(filepath.Dir(file)):
			tracked, err := c.Git(ctx, "ls-files", "--", ":(top,literal)"+name)
			if err == nil && tracked == "" {
				found = append(found, "?? "+path.Dir(name))
			}
			return err
		case known[name] || name == ".git":
		case d.Name() == ".git":
			found = append(found, "?? "+name)
			if d.IsDir() {
				return fs.SkipDir
			}
		case known != nil && !d.IsDir():
			found = append(found, "?? "+name)
		}
		return nil
	})
	if err != nil {
		what := ""
		if c.lost != "" {
			what = "is left from a removal that failed and "
		}
		return nil, fmt.Errorf("%w: worktree %s %scannot all be read; make it readable and clean it again: %w", state.ErrConflict, c.dir, what, err)
	}
	return found, nil
}

func bareRepository(dir string) bool {
	for _, name := range []string{"objects", "refs"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

func namePaths(lines []string) string {
	names := []string{}
	for _, line := range lines[:min(len(lines), 5)] {
		names = append(names, line[3:])
	}
	if more := len(lines) - len(names); more > 0 {
		names = append(names, "and "+strconv.Itoa(more)+" more")
	}
	return strings.Join(names, ", ")
}
