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

	"github.com/atqamz/hand/internal/gitcfg"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func (r *runner) projectStore(command string) (*state.Store, error) {
	if r.inWorktree(r.ctx()) {
		return nil, fmt.Errorf("%w: `hand %s` is for the operator or the supervisor, and this is a worker's worktree", state.ErrConflict, command)
	}
	return r.store()
}

func cmdProjectMove(r *runner, args []string) error {
	set := flags("project move")
	other := set.Bool("other-repo", false, "take a folder whose repository is not, or cannot be shown to be, the recorded one")
	pos, err := parse(set, args, 2)
	if err != nil {
		return err
	}
	st, err := r.projectStore("project move")
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	p, err := projectByName(ctx, st, pos[0])
	if err != nil {
		return err
	}
	if !filepath.IsAbs(pos[1]) {
		return fmt.Errorf("%w: repo %q must be an absolute path", state.ErrInvalid, pos[1])
	}
	repo := filepath.Clean(pos[1])
	if err := gitcfg.Repository(ctx, repo); err != nil {
		return err
	}
	now, err := gitcfg.Read(ctx, repo)
	if err != nil {
		return err
	}
	if err := gitcfg.Startable(ctx, repo); err != nil {
		return err
	}
	if !*other && !sameFile(repo, p.Repo) {
		why, err := otherRepository(ctx, st, p, repo)
		if err != nil {
			return err
		}
		if why != "" {
			return fmt.Errorf("%w: %s, so nothing changed; pass --other-repo if %s is the right folder", state.ErrConflict, why, repo)
		}
	}
	from, moved, err := st.MoveProject(ctx, p.Name, repo, now.Digest())
	if errors.Is(err, state.ErrConflict) {
		if _, gone := os.Stat(p.Repo); errors.Is(gone, fs.ErrNotExist) {
			return fmt.Errorf("%w; %s is gone, and a worktree is cleaned from it, so put it back first", err, p.Repo)
		}
	}
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("project", p.Name)
	d.Field("repo", repo)
	if !moved {
		d.Field("status", "unchanged")
		return r.print(&d)
	}
	d.Field("status", "moved")
	d.Field("was", from)
	return r.print(&d)
}

// otherRepository says why repo is not the project's repository, or nothing: it compares the origin remotes, else the first commits, and with the old folder gone looks for a branch Hand made for the project.
func otherRepository(ctx context.Context, st *state.Store, p state.Project, repo string) (string, error) {
	origin := func(dir string) string {
		out, err := gitcfg.Run(ctx, dir, "remote", "get-url", "origin")
		if err != nil {
			return ""
		}
		return runnerpkg.Origin(out)
	}
	lines := func(dir string, args ...string) ([]string, error) {
		out, err := gitcfg.Run(ctx, dir, args...)
		return strings.Fields(out), err
	}
	err := gitcfg.Repository(ctx, p.Repo)
	var none gitcfg.NoRepoError
	switch {
	case errors.As(err, &none):
		branches, err := st.ProjectBranches(ctx, p.Name)
		if err != nil {
			return "", err
		}
		refs, err := lines(repo, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
		if err != nil {
			return "", err
		}
		if slices.ContainsFunc(branches, func(branch string) bool {
			return slices.ContainsFunc(refs, func(ref string) bool {
				return ref == "refs/heads/"+branch || strings.HasPrefix(ref, "refs/remotes/") && strings.HasSuffix(ref, "/"+branch)
			})
		}) {
			return "", nil
		}
		return fmt.Sprintf("%s is gone and %s has no branch of an attempt of %s, so the two cannot be compared", p.Repo, repo, p.Name), nil
	case err != nil:
		return "", err
	}
	why := fmt.Sprintf("%s is another repository than %s of project %s", repo, p.Repo, p.Name)
	if have := origin(p.Repo); have != "" {
		if have == origin(repo) {
			return "", nil
		}
		return why, nil
	}
	old, err := lines(p.Repo, "rev-list", "--max-parents=0", "--all")
	if err != nil {
		return "", err
	}
	now, err := lines(repo, "rev-list", "--max-parents=0", "--all")
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(old, func(commit string) bool { return slices.Contains(now, commit) }) {
		return "", nil
	}
	return why, nil
}

func cmdProjectRetire(r *runner, args []string) error {
	pos, err := parse(flags("project retire"), args, 1)
	if err != nil {
		return err
	}
	st, err := r.projectStore("project retire")
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	p, err := projectByName(ctx, st, pos[0])
	if err != nil {
		return err
	}
	retired, open, err := st.RetireProject(ctx, p.Name)
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("project", p.Name)
	status := "unchanged"
	if retired {
		status = "retired"
	}
	d.Field("status", status)
	if len(open) > 0 {
		refs := make([]string, len(open))
		for i, id := range open {
			refs[i] = state.TaskRef(id)
		}
		d.Field("open_tasks", strings.Join(refs, " "))
	}
	d.Help("Bring it back: `hand project restore " + p.Name + "`")
	return r.print(&d)
}

func cmdProjectRestore(r *runner, args []string) error {
	pos, err := parse(flags("project restore"), args, 1)
	if err != nil {
		return err
	}
	st, err := r.projectStore("project restore")
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	restored, err := st.RestoreProject(ctx, pos[0])
	if errors.Is(err, state.ErrNotFound) {
		all, listErr := st.AllProjects(ctx)
		if listErr != nil {
			return listErr
		}
		var off []string
		for _, p := range all {
			if p.Retired != "" {
				off = append(off, p.Name)
			}
		}
		if len(off) > 0 {
			return fmt.Errorf("%w; off the list: %s", err, strings.Join(off, ", "))
		}
	}
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("project", pos[0])
	status := "unchanged"
	if restored {
		status = "restored"
	}
	d.Field("status", status)
	return r.print(&d)
}
