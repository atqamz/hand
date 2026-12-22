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
	link, err := os.ReadFile(filepath.Join(dir, ".git"))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(link)), "gitdir: ")
	if err != nil || !ok {
		return false, nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	_, err = os.Stat(target)
	return errors.Is(err, fs.ErrNotExist), nil
}

type checkout struct {
	gitcfg.Repo
	head  string
	lost  bool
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
	co := checkout{Repo: g.Over(dir, strings.TrimSpace(gitDir), filepath.Join(tmp, "index")), head: branch, lost: true, index: tmp}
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
	if c.lost {
		args = append(args, "--no-renames")
	}
	out, err := c.Git(ctx, args...)
	if err != nil {
		return nil, err
	}
	lines := strings.FieldsFunc(out, func(r rune) bool { return r == '\n' })
	if !c.lost {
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
	return kept, nil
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
