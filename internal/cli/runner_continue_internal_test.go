package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/gitcfg"
)

func TestTheBranchOfAContinuedAttemptOnlyMovesForward(t *testing.T) {
	t.Parallel()
	const branch = "hand/f0000000000aa/t1-a1"
	for _, c := range []struct {
		name          string
		local, remote string
		gone, held    bool
		fetch         string
		want          string
		warning, err  string
	}{
		{name: "only on the runner", local: "one", want: "one"},
		{name: "only on origin", remote: "one", want: "one"},
		{name: "the same", local: "one", remote: "one", want: "one"},
		{name: "ahead of origin", local: "two", remote: "one", want: "two"},
		{name: "ahead of origin, with a fetch setting that writes branches", local: "two", remote: "one", fetch: "+refs/heads/*:refs/heads/*", want: "two"},
		{name: "behind origin", local: "one", remote: "two", want: "two"},
		{name: "behind origin and checked out", local: "one", remote: "two", held: true, want: "one", err: "switch that folder to another branch"},
		{name: "apart from origin", local: "two", remote: "other", want: "two", warning: "commits only on this machine: 1, commits only on origin: 1"},
		{name: "origin does not answer", local: "one", remote: "two", gone: true, want: "one", warning: "origin did not answer"},
		{name: "only on an origin that does not answer", remote: "one", gone: true, err: "origin did not give it"},
		{name: "nowhere", err: "neither on this runner nor on origin"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx, root := context.Background(), t.TempDir()
			origin, repo := filepath.Join(root, "origin"), filepath.Join(root, "repo")
			git := func(args ...string) string {
				t.Helper()
				cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %q: %v: %s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			git("init", "-q", "--bare", origin)
			git("init", "-q", repo)
			git("-C", repo, "remote", "add", "origin", origin)
			commit := func(tag string) {
				git("-C", repo, "commit", "-q", "--allow-empty", "-m", tag)
				git("-C", repo, "tag", tag)
			}
			commit("one")
			commit("two")
			git("-C", repo, "checkout", "-q", "--detach", "one")
			commit("other")
			if c.remote != "" {
				git("-C", repo, "push", "-q", "origin", "refs/tags/"+c.remote+"^{commit}:refs/heads/"+branch)
			}
			if c.local != "" {
				git("-C", repo, "branch", "--no-track", branch, c.local)
			}
			if c.fetch != "" {
				git("-C", repo, "config", "remote.origin.fetch", c.fetch)
			}
			if c.held {
				git("-C", repo, "worktree", "add", "-q", filepath.Join(root, "held"), branch)
			}
			if c.gone {
				if err := os.Rename(origin, origin+".away"); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := gitcfg.Read(ctx, repo)
			if err != nil {
				t.Fatal(err)
			}
			g, err := gitcfg.Open(ctx, "app", repo, cfg.Digest())
			if err != nil {
				t.Fatal(err)
			}
			warning, err := continuedBranch(ctx, g, branch)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("err = %v, want %q", err, c.err)
				}
			} else if err != nil || !strings.Contains(warning, c.warning) || (warning == "") != (c.warning == "") {
				t.Fatalf("warning = %q, %v, want %q", warning, err, c.warning)
			}
			if c.want == "" {
				return
			}
			if got, want := git("-C", repo, "rev-parse", "refs/heads/"+branch), git("-C", repo, "rev-parse", c.want+"^{commit}"); got != want {
				t.Fatalf("the branch is at %s, want %s", got, c.want)
			}
			if c.remote != "" && !c.gone {
				if got, want := git("-C", origin, "rev-parse", "refs/heads/"+branch), git("-C", repo, "rev-parse", c.remote+"^{commit}"); got != want {
					t.Fatalf("origin moved to %s, want %s", got, c.remote)
				}
			}
		})
	}
}
