package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/toon"
)

func TestFleetListShowsEveryRegisteredFleet(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	alpha := field(h.ok("init", "--name", "alpha"), "id")
	other := t.TempDir()
	beta := field(h.ok("init", "--name", "beta", other), "id")
	gone := t.TempDir()
	dead := field(h.ok("init", gone), "id")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	h.cwd = t.TempDir()
	h.vars["HAND_HOME"] = ""
	out := h.ok("fleet", "list")
	for _, want := range []string{"fleets[3]{id,name,home,state}:", alpha + ",alpha," + toon.Value(h.home) + ",ok", beta + ",beta," + toon.Value(other) + ",ok", dead + `,"",` + toon.Value(gone) + ",missing"} {
		if !strings.Contains(out, want) {
			t.Fatalf("fleet list missing %q:\n%s", want, out)
		}
	}
}

func TestInitAfterAMoveSkipsAWorktreeWithoutAGitFile(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	inner := filepath.Join(fx.h.home, "projects", "inner")
	if err := os.MkdirAll(filepath.Dir(inner), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(gitRepo(t), inner); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("project", "add", "inner", inner)
	fx.h.ok("task", "add", "inner", "Inner work one")
	fx.h.ok("task", "add", "inner", "Inner work two")
	fx.h.ok("task", "start", "t2")
	fx.h.ok("task", "start", "t3")
	wt2 := field(fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2"), "worktree")
	wt3 := field(fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t3"), "worktree")
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "stop", "a2")
	if err := os.Remove(filepath.Join(wt3, ".git")); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(fx.h.home, moved); err != nil {
		t.Fatal(err)
	}
	fx.h.home = moved
	if out, err := exec.Command("git", "-C", wt2, "status", "--short").CombinedOutput(); err == nil {
		t.Fatalf("worktree still works before repair: %s", out)
	}
	fx.h.ok("init")
	if out, err := exec.Command("git", "-C", wt2, "status", "--short").CombinedOutput(); err != nil {
		t.Fatalf("worktree broken after init: %v: %s", err, out)
	}
	if _, err := os.Stat(wt3); err != nil {
		t.Fatalf("skipped worktree left nothing for attempt clean: %v", err)
	}
}

func TestInitAfterAMoveRepairsWorktreesOfProjectsInsideTheHome(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name                     string
		relative, forgot, noLink bool
		linked, named            bool
		refusal                  string
	}{
		{name: "absolute links"},
		{name: "relative links moved deeper", relative: true, refusal: "1 commit(s)"},
		{name: "relative links and no .git file", relative: true, noLink: true, named: true, refusal: "git still has a record"},
		{name: "a worktree git forgot", forgot: true, named: true},
		{name: "no .git file in the only worktree", noLink: true},
		{name: "a link in place of the worktree", forgot: true, linked: true, named: true, refusal: "removes nothing through it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.linked && runtime.GOOS == "windows" {
				t.Skip("a symlink needs rights a Windows runner may lack")
			}
			fx := newAttemptFixture(t)
			inner := filepath.Join(fx.h.home, "projects", "inner")
			if err := os.MkdirAll(filepath.Dir(inner), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(gitRepo(t), inner); err != nil {
				t.Fatal(err)
			}
			if c.relative {
				gitIn(t, inner, "config", "worktree.useRelativePaths", "true")
			}
			fx.h.ok("project", "add", "inner", inner)
			fx.h.ok("task", "add", "inner", "Inner work")
			fx.h.ok("task", "start", "t2")
			wt := field(fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2"), "worktree")
			fx.h.ok("attempt", "stop", "a1")
			gitIn(t, wt, "checkout", "-q", "--detach")
			gitIn(t, wt, "commit", "-q", "--allow-empty", "-m", "on no branch")
			if c.forgot {
				if err := os.RemoveAll(filepath.Join(inner, ".git", "worktrees", filepath.Base(wt))); err != nil {
					t.Fatal(err)
				}
			}
			if c.noLink {
				if err := os.Remove(filepath.Join(wt, ".git")); err != nil {
					t.Fatal(err)
				}
			}
			if c.linked {
				replaceWithLink(t, wt, t.TempDir())
			}
			moved := filepath.Join(t.TempDir(), "two", "deeper")
			if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(fx.h.home, moved); err != nil {
				t.Fatal(err)
			}
			fx.h.home = moved
			works := func() ([]byte, error) { return exec.Command("git", "-C", wt, "status", "--short").CombinedOutput() }
			if out, err := works(); err == nil && !c.noLink {
				t.Fatalf("worktree still works before repair: %s", out)
			}
			init := fx.h.ok("init")
			if named := strings.Contains(init, "of a1 was not repaired") && strings.Contains(init, "`hand attempt clean a1`"); named != c.named {
				t.Fatalf("init named the worktree = %v:\n%s", named, init)
			}
			if !c.named {
				if _, err := os.Stat(filepath.Join(wt, ".git")); err != nil {
					t.Fatal(err)
				}
				if out, err := works(); err != nil {
					t.Fatalf("worktree broken after init: %v: %s", err, out)
				}
			}
			if list := fx.h.ok("project", "list"); !strings.Contains(list, "inner,"+toon.Value(filepath.Join(moved, "projects", "inner"))) {
				t.Fatalf("project list = %q", list)
			}
			if c.refusal == "" {
				return
			}
			if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 3 || !strings.Contains(errOut, c.refusal) {
				t.Fatalf("clean code=%d stderr=%q", code, errOut)
			}
			if _, err := os.Stat(wt); err != nil {
				t.Fatal(err)
			}
		})
	}
}
