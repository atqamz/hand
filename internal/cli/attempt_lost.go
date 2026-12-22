package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/state"
)

// git worktree remove forgets a worktree even when it cannot delete the folder.
func lostWorktree(ctx context.Context, g gitcfg.Repo, dir string) (bool, error) {
	list, err := g.Git(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	here, err := os.Stat(dir)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(list, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			if known, err := os.Stat(path); err == nil && os.SameFile(here, known) {
				return false, nil
			}
		}
	}
	if info, err := os.Lstat(dir); err != nil {
		return false, err
	} else if !info.IsDir() {
		return false, fmt.Errorf("%w: worktree %s is not the folder Hand made but a link or a file; Hand removes nothing through it, remove it yourself", state.ErrConflict, dir)
	}
	switch link, err := os.ReadFile(filepath.Join(dir, ".git")); {
	case errors.Is(err, fs.ErrNotExist):
		name := filepath.Base(dir)
		gone, err := noRecord(ctx, g, name)
		if err != nil || gone {
			return gone, err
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
		if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return noRecord(ctx, g, filepath.Base(target))
	}
}

// A move can break both links while git keeps the record; a record naming another folder that exists is that folder's.
func noRecord(ctx context.Context, g gitcfg.Repo, name string) (bool, error) {
	common, err := g.Git(ctx, "rev-parse", "--git-common-dir")
	if err != nil {
		return false, err
	}
	record := filepath.Join(resolve(g.Dir, strings.TrimSpace(common)), "worktrees", name)
	if _, err := os.Stat(record); errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	other, err := os.ReadFile(filepath.Join(record, "gitdir"))
	if err != nil {
		return false, nil
	}
	_, err = os.Stat(resolve(record, strings.TrimSpace(string(other))))
	return err == nil, nil
}

func resolve(base, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(base, path)
}

type checkout struct {
	gitcfg.Repo
	head  string
	lost  string
	index string
}

func openCheckout(ctx context.Context, g gitcfg.Repo, dir, branch string, lost bool) (checkout, error) {
	if !lost {
		return checkout{Repo: g.In(dir), head: "HEAD"}, nil
	}
	gitDir, err := g.Git(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return checkout{}, err
	}
	tmp, err := os.MkdirTemp("", "hand-index-*")
	if err != nil {
		return checkout{}, err
	}
	co := checkout{Repo: g.Over(dir, strings.TrimSpace(gitDir), filepath.Join(tmp, "index")), head: branch, lost: dir, index: tmp}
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

func (c checkout) changes(ctx context.Context) ([]string, error) {
	args := []string{"status", "--porcelain", "--untracked-files=all"}
	if c.lost != "" {
		args = append(args, "--no-renames")
	}
	out, err := c.Git(ctx, args...)
	if err != nil {
		return nil, err
	}
	lines := strings.FieldsFunc(out, func(r rune) bool { return r == '\n' })
	if c.lost == "" {
		return lines, nil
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
	unseen, err := c.unseen(ctx, kept)
	return append(kept, unseen...), err
}

// git status says nothing of a file in a submodule folder, in a nested .git or in a folder it cannot open.
func (c checkout) unseen(ctx context.Context, status []string) ([]string, error) {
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
	for _, line := range status {
		known[line[3:]] = true
	}
	var found []string
	err := filepath.WalkDir(c.lost, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(c.lost, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		switch {
		case d.IsDir() && known[name+"/"]:
			return fs.SkipDir
		case known[name]:
		case d.Name() == ".git":
			found = append(found, "?? "+name)
			if d.IsDir() {
				return fs.SkipDir
			}
		case !d.IsDir():
			found = append(found, "?? "+name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: worktree %s is left from a removal that failed and cannot all be read; make it readable and clean it again, or pass --discard: %w", state.ErrConflict, c.lost, err)
	}
	return found, nil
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
