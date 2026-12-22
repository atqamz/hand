package cli_test

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/state"
)

func TestCleanAfterARemovalThatFailedHalfway(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder mode that stops a delete")
	}
	for _, c := range []struct {
		name    string
		change  func(t *testing.T, repo, wt, outside string)
		dirty   []string
		refusal string
		always  bool
		linux   bool
	}{
		{name: "only deleted files", change: func(*testing.T, string, string, string) {}},
		{name: "a modified file", dirty: []string{" M sub/keep.txt"}, refusal: "in sub/keep.txt", change: func(t *testing.T, _, wt, _ string) {
			if err := os.WriteFile(filepath.Join(wt, "sub", "keep.txt"), []byte("edited"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a new file in a submodule folder", dirty: []string{"?? mod/new"}, refusal: "in mod/new", change: func(t *testing.T, _, wt, _ string) {
			writeIn(t, wt, "mod/new")
		}},
		{name: "a submodule that lost its .git", dirty: []string{"?? mod/changed", "?? mod/new"}, refusal: "in mod/changed, mod/new", change: func(t *testing.T, _, wt, _ string) {
			writeIn(t, wt, "mod/changed")
			writeIn(t, wt, "mod/new")
		}},
		{name: "a repository made over tracked files", dirty: []string{"?? sub/.git"}, refusal: "in sub/.git", change: func(t *testing.T, _, wt, _ string) {
			gitIn(t, wt, "init", "-q", "sub")
		}},
		{name: "a repository in an ignored folder", dirty: []string{"?? out/nest/.env", "?? out/nest/.git"}, refusal: "in out/nest/.env, out/nest/.git", change: func(t *testing.T, repo, wt, _ string) {
			exclude(t, repo, "out/")
			writeIn(t, wt, "out/node_modules/p/index.js")
			gitIn(t, wt, "init", "-q", "out/nest")
			writeIn(t, wt, "out/nest/.env")
		}},
		{name: "a bare repository in an ignored folder", dirty: []string{"?? out/bare.git"}, refusal: "in out/bare.git", change: func(t *testing.T, repo, wt, _ string) {
			exclude(t, repo, "out/")
			gitIn(t, wt, "clone", "-q", "--bare", repo, filepath.Join("out", "bare.git"))
		}},
		{name: "a folder that cannot be read", refusal: "cannot all be read", change: func(t *testing.T, _, wt, _ string) {
			if err := os.Mkdir(filepath.Join(wt, "closed"), 0o000); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a file written while processes are ended", refusal: "in late.txt", linux: true, change: func(t *testing.T, _, wt, _ string) {
			onTerm(t, wt, "echo late >late.txt")
		}},
		{name: "a link out of the worktree", dirty: []string{"?? sub"}, refusal: "in sub;", change: func(t *testing.T, _, wt, outside string) {
			replaceWithLink(t, filepath.Join(wt, "sub"), outside)
		}},
		{name: "a branch that is gone", refusal: "cannot be compared with branch", change: func(t *testing.T, repo, _, _ string) {
			gitIn(t, repo, "branch", "-D", gitIn(t, repo, "branch", "--list", "--format=%(refname:short)", "hand/*"))
		}},
		{name: "a link in place of the worktree", refusal: "removes nothing through it", always: true, change: func(t *testing.T, _, wt, outside string) {
			replaceWithLink(t, wt, outside)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.linux && runtime.GOOS != "linux" {
				t.Skip("only Linux ends the processes of a worktree")
			}
			fx := newAttemptFixture(t)
			fx.start()
			fx.h.ok("attempt", "stop", "a1")
			wt, outside := fx.h.worktree("t1-a1"), t.TempDir()
			sub, keep := filepath.Join(wt, "sub"), filepath.Join(outside, "sub", "keep.txt")
			for _, name := range []string{"fixture/HEAD", "fixture/objects/o", "fixture/refs/r"} {
				writeIn(t, wt, name)
			}
			for _, path := range []string{filepath.Join(sub, "keep.txt"), keep} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("kept"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			gitIn(t, wt, "add", "sub", "fixture")
			gitIn(t, wt, "update-index", "--add", "--cacheinfo", "160000,"+gitIn(t, wt, "rev-parse", "HEAD")+",mod")
			if err := os.Mkdir(filepath.Join(wt, "mod"), 0o755); err != nil {
				t.Fatal(err)
			}
			gitIn(t, wt, "commit", "-q", "-m", "sub")
			if err := os.Chmod(sub, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
			if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code == 0 || !strings.Contains(errOut, "ermission denied") {
				t.Fatalf("first clean code=%d stderr=%q", code, errOut)
			}
			if list := gitIn(t, fx.repo, "worktree", "list"); strings.Contains(list, "t1-a1") {
				t.Fatalf("git still tracks the worktree, so nothing failed halfway: %s", list)
			}
			if err := os.Chmod(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			c.change(t, fx.repo, wt, outside)
			if c.dirty != nil {
				st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = st.Close() })
				_, dirty := cli.CleanHooks(fx.h.env(io.Discard, io.Discard), fx.h.home, "", st)
				lines, err := dirty(t.Context(), 1)
				if err != nil || !slices.Equal(lines, c.dirty) {
					t.Fatalf("dirty list = %q, %v; want %q", lines, err, c.dirty)
				}
			}
			args := []string{"attempt", "clean", "a1"}
			if c.refusal != "" {
				if _, errOut, code := fx.h.run(args...); code == 0 || !strings.Contains(errOut, c.refusal) {
					t.Fatalf("second clean code=%d stderr=%q", code, errOut)
				}
				if _, err := os.Lstat(filepath.Join(wt, "sub")); err != nil {
					t.Fatalf("leftover lost: %v", err)
				}
				args = []string{"attempt", "clean", "--discard", "a1"}
			}
			_, errOut, code := fx.h.run(args...)
			_, err := os.Lstat(wt)
			switch {
			case c.always && (code != 3 || err != nil):
				t.Fatalf("discard through a link: code=%d stderr=%q, %v", code, errOut, err)
			case !c.always && (code != 0 || !os.IsNotExist(err)):
				t.Fatalf("clean code=%d stderr=%q, leftover %v", code, errOut, err)
			}
			if _, err := os.Stat(keep); err != nil {
				t.Fatalf("a file outside the worktree was removed: %v", err)
			}
		})
	}
}

func TestCleanKeepsRepositoriesInATrackedWorktree(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, held string
		change     func(t *testing.T, repo, wt string)
		late       bool
		unreadable bool
	}{
		{name: "in an ignored folder", held: "out/nest/.git", change: func(t *testing.T, _, wt string) {
			gitIn(t, wt, "init", "-q", "out/nest")
			gitIn(t, filepath.Join(wt, "out", "nest"), "commit", "-q", "--allow-empty", "-m", "nested")
		}},
		{name: "over tracked files", held: "sub/.git", change: func(t *testing.T, _, wt string) {
			gitIn(t, wt, "init", "-q", "sub")
		}},
		{name: "bare in an ignored folder", held: "out/bare.git", change: func(t *testing.T, repo, wt string) {
			gitIn(t, wt, "clone", "-q", "--bare", repo, filepath.Join("out", "bare.git"))
		}},
		{name: "made while processes are ended", held: "out/late/.git", late: true, change: func(t *testing.T, _, wt string) {
			onTerm(t, wt, "git init -q out/late")
		}},
		{name: "a folder that cannot be read", held: "out/closed", unreadable: true, change: func(t *testing.T, _, wt string) {
			writeIn(t, wt, "out/closed/work")
			closed := filepath.Join(wt, "out", "closed")
			if err := os.Chmod(closed, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
		}},
		{name: "none, only build output and a tracked bare fixture", change: func(t *testing.T, _, wt string) {
			writeIn(t, wt, "out/node_modules/p/index.js")
			writeIn(t, wt, "out/HEAD")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.late && runtime.GOOS != "linux" {
				t.Skip("only Linux ends the processes of a worktree")
			}
			if c.unreadable && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("needs a folder mode that stops a read")
			}
			fx := newAttemptFixture(t)
			fx.start()
			fx.h.ok("attempt", "stop", "a1")
			wt := fx.h.worktree("t1-a1")
			exclude(t, fx.repo, "out/")
			for _, name := range []string{"sub/keep.txt", "fixture/HEAD", "fixture/objects/o", "fixture/refs/r"} {
				writeIn(t, wt, name)
			}
			gitIn(t, wt, "add", "sub", "fixture")
			gitIn(t, wt, "commit", "-q", "-m", "tracked")
			c.change(t, fx.repo, wt)
			if c.held == "" {
				fx.h.ok("attempt", "clean", "a1")
				mustExist(t, wt, false)
				return
			}
			st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			_, dirty := cli.CleanHooks(fx.h.env(io.Discard, io.Discard), fx.h.home, "", st)
			if lines, err := dirty(t.Context(), 1); !c.late && !c.unreadable && (err != nil || !slices.Equal(lines, []string{"?? " + c.held})) {
				t.Fatalf("dirty list = %q, %v", lines, err)
			}
			_, errOut, code := fx.h.run("attempt", "clean", "a1")
			if code != 3 || !strings.Contains(errOut, c.held) {
				t.Fatalf("clean code=%d stderr=%q", code, errOut)
			}
			mustExist(t, filepath.Join(wt, filepath.FromSlash(c.held)), true)
			if c.unreadable {
				if err := os.Chmod(filepath.Join(wt, filepath.FromSlash(c.held)), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			fx.h.ok("attempt", "clean", "--discard", "a1")
			mustExist(t, wt, false)
		})
	}
}

func TestASecondFleetKeepsItsOwnWorktreeRecord(t *testing.T) {
	t.Parallel()
	for _, away := range []bool{false, true} {
		t.Run("folder away "+strconv.FormatBool(away), func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			fx.start()
			fx.h.ok("attempt", "stop", "a1")
			mine := fx.h.worktree("t1-a1")
			record := filepath.Join(fx.repo, ".git", "worktrees", "t1-a1")
			if err := os.RemoveAll(record); err != nil {
				t.Fatal(err)
			}
			other := newHarness(t)
			other.vars = fx.h.vars
			other.ok("init")
			other.ok("project", "add", "app", fx.repo)
			other.ok("task", "add", "app", "Other work")
			other.ok("task", "start", "t1")
			theirs := field(other.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1"), "worktree")
			other.ok("attempt", "stop", "a1")
			gitdir := func() string {
				b, err := os.ReadFile(filepath.Join(record, "gitdir"))
				if err != nil {
					t.Fatalf("the other fleet lost its record: %v", err)
				}
				return string(b)
			}
			before := gitdir()
			if away {
				if err := os.Rename(theirs, theirs+".away"); err != nil {
					t.Fatal(err)
				}
			}
			fx.h.ok("init")
			if got := gitdir(); got != before {
				t.Fatalf("init pointed the other fleet's record at %q", got)
			}
			fx.h.ok("attempt", "clean", "a1")
			mustExist(t, mine, false)
			if got := gitdir(); got != before {
				t.Fatalf("clean changed the other fleet's record to %q", got)
			}
			if away {
				if err := os.Rename(theirs+".away", theirs); err != nil {
					t.Fatal(err)
				}
			}
			gitIn(t, theirs, "status", "--short")
		})
	}
}

func exclude(t *testing.T, repo, line string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeIn(t *testing.T, dir, name string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("work"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func onTerm(t *testing.T, dir, script string) {
	t.Helper()
	cmd := exec.Command("bash", "-c", `trap "`+script+`; exit" TERM; echo ready; read x`)
	cmd.Dir = dir
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = in.Close()
		<-done
	})
}

func replaceWithLink(t *testing.T, path, target string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}
