package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectMoveTakesOnlyTheSameRepository(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	old := gitRepo(t)
	h.ok("project", "add", "app", old)
	clone := func(from, origin string) string {
		dir := filepath.Join(t.TempDir(), "clone")
		if out, err := exec.Command("git", "clone", "-q", from, dir).CombinedOutput(); err != nil {
			t.Fatalf("clone: %v: %s", err, out)
		}
		if origin != "" {
			gitIn(t, dir, "remote", "set-url", "origin", origin)
		}
		return dir
	}
	origin := gitIn(t, old, "remote", "get-url", "origin")
	same, other := clone(old, origin), clone(old, "https://example.com/other/app.git")
	for _, c := range []struct {
		name, path string
		code       int
	}{
		{"not a folder", filepath.Join(old, "nothing"), 2},
		{"not a clone", t.TempDir(), 2},
		{"relative", "app", 2},
		{"another repository", other, 3},
		{"another clone", same, 0},
	} {
		if _, errOut, code := h.run("project", "move", "app", c.path); code != c.code {
			t.Errorf("%s: exit %d, want %d: %s", c.name, code, c.code, errOut)
		}
	}
	if list := h.ok("project", "list"); !strings.Contains(list, same) {
		t.Fatalf("list = %s", list)
	}
	if out := h.ok("project", "trust", "app"); !strings.Contains(out, "status: unchanged") {
		t.Fatalf("the move did not record the settings of the new folder: %s", out)
	}
	renamed := filepath.Join(t.TempDir(), "renamed")
	if err := os.Rename(same, renamed); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("project", "move", "app", renamed); code != 3 || !strings.Contains(errOut, "is gone") {
		t.Fatalf("a folder that cannot be compared = %d %s", code, errOut)
	}
	h.ok("project", "move", "--other-repo", "app", renamed)
	if out := h.ok("project", "move", "--other-repo", "app", other); !strings.Contains(out, "status: moved") {
		t.Fatalf("the flag = %s", out)
	}
}

func TestProjectMoveKnowsARenamedFolderByItsAttemptBranches(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.startDefault()
	for _, args := range [][]string{{"project", "retire", "app"}, {"project", "move", "--other-repo", "app", gitRepo(t)}} {
		if _, errOut, code := fx.h.run(args...); code != 3 || !strings.Contains(errOut, "attempt a1 of t1 is running") {
			t.Errorf("%v with a live attempt = %d %s", args, code, errOut)
		}
	}
	fx.h.ok("attempt", "stop", "a1")
	if _, errOut, code := fx.h.run("project", "retire", "app"); code != 3 || !strings.Contains(errOut, "hand attempt clean a1") {
		t.Fatalf("retire with an open worktree = %d %s", code, errOut)
	}
	kept := fx.repo + ".kept"
	if err := os.Rename(fx.repo, kept); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := fx.h.run("project", "move", "--other-repo", "app", gitRepo(t)); code != 3 || !strings.Contains(errOut, "put it back first") {
		t.Fatalf("move with the old folder gone and a worktree open = %d %s", code, errOut)
	}
	if err := os.Rename(kept, fx.repo); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("attempt", "clean", "a1", "--discard")
	gitIn(t, fx.repo, "branch", "-f", fx.h.branch("t1-a1"), "HEAD")
	renamed := filepath.Join(t.TempDir(), "renamed")
	if err := os.Rename(fx.repo, renamed); err != nil {
		t.Fatal(err)
	}
	if out := fx.h.ok("project", "move", "app", renamed); !strings.Contains(out, "status: moved") {
		t.Fatalf("move = %s", out)
	}
}

func TestProjectChangesAreNotForWorkers(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.startDefault()
	fx.h.cwd = fx.h.worktree("t1-a1")
	for _, args := range [][]string{{"move", "app", fx.repo}, {"retire", "app"}, {"restore", "app"}} {
		if _, errOut, code := fx.h.run(append([]string{"project"}, args...)...); code != 3 || !strings.Contains(errOut, "operator or the supervisor") {
			t.Errorf("%v from a worktree = %d %s", args, code, errOut)
		}
	}
}
