package cli_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func gone(pid int) bool {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !alive(pid) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func TestStopKillsTheWorkerProcessGroup(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	pid := fx.rt.lastPID()
	if out := fx.h.ok("attempt", "stop", "a1"); !strings.Contains(out, "status: stopped") {
		t.Fatalf("stop = %q", out)
	}
	if !gone(pid) {
		t.Fatalf("worker %d still alive", pid)
	}
	if _, errOut, code := fx.h.run("attempt", "stop", "a1"); code != 3 || !strings.Contains(errOut, "attempt a1 is stopped") {
		t.Fatalf("second stop code=%d stderr=%q", code, errOut)
	}
	if out := fx.h.ok("task", "done", "t1"); !strings.Contains(out, "status: done") {
		t.Fatalf("task done after stop = %q", out)
	}
}

func TestStopNeverSignalsAProcessWithAnotherStartMarker(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.rt.set(func(rt *fakeRuntime) { rt.marker, rt.runsIn = "1", t.TempDir() })
	fx.start()
	fx.awaitWorker()
	pid := fx.rt.lastPID()
	out := fx.h.ok("attempt", "stop", "a1")
	if !strings.Contains(out, "status: exited") || !strings.Contains(out, "root process already gone") {
		t.Fatalf("stop = %q", out)
	}
	if !alive(pid) {
		t.Fatal("a process with another start marker was signalled")
	}
}

func TestCleanProtectsLiveWorkersAndUncommittedWork(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 3 || !strings.Contains(errOut, "attempt a1 is running; stop it first") {
		t.Fatalf("clean live code=%d stderr=%q", code, errOut)
	}
	fx.h.ok("attempt", "stop", "a1")
	wt := fx.h.worktree("t1-a1")
	if err := os.WriteFile(filepath.Join(wt, "wip.txt"), []byte("draft"), 0o644); err != nil {
		t.Fatal(err)
	}
	restored := fx.rt.addShell(t, wt, "")
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 3 || !strings.Contains(errOut, "uncommitted changes") {
		t.Fatalf("clean dirty code=%d stderr=%q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(wt, "wip.txt")); err != nil {
		t.Fatalf("uncommitted work lost: %v", err)
	}
	if out := fx.h.ok("attempt", "clean", "--discard", "a1"); !strings.Contains(out, "removed: "+toon.Value(wt)) {
		t.Fatalf("clean = %q", out)
	}
	if _, err := os.Stat(wt); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("worktree still there: %v", err)
	}
	if !fx.rt.isClosed(restored) {
		t.Fatal("a terminal left inside the worktree was not closed")
	}
	if out, err := exec.Command("git", "-C", fx.repo, "rev-parse", "--verify", fx.h.branch("t1-a1")).CombinedOutput(); err != nil {
		t.Fatalf("branch deleted: %s", out)
	}
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 3 || !strings.Contains(errOut, "already cleaned") {
		t.Fatalf("clean twice code=%d stderr=%q", code, errOut)
	}
}

func TestCleanEndsAWorkerThatOutlivesItsClosedTerminal(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.awaitWorker()
	moveExec(t, openMoveDB(t, fx.h.home), `UPDATE attempt SET status = 'failed', ended_at = ? WHERE id = 1`, "2026-09-27T00:00:00Z")
	noneAlive := func(when string) {
		for _, w := range recordedWorkers(filepath.Join(fx.h.vars["PATH"], "pids")) {
			if workerAlive(w.pid, w.marker) {
				t.Errorf("worker %d still runs when %s", w.pid, when)
			}
		}
	}
	fx.rt.set(func(rt *fakeRuntime) {
		rt.closeLeaves = true
		rt.onClose = func() { noneAlive("its terminal is closed") }
	})
	fx.h.ok("attempt", "clean", "a1")
	noneAlive("its worktree is removed")
}

func TestCleanAfterTheWorktreeVanished(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	wt := endAttempts(fx, 4)
	away := wt(2) + ".away"
	if err := os.Rename(wt(2), away); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(wt(1)); err != nil {
		t.Fatal(err)
	}
	gitIn(t, fx.repo, "worktree", "lock", wt(3))
	if err := os.RemoveAll(wt(3)); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), filepath.Base(filepath.Dir(wt(4))), "t4-a4")
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, fx.repo, "worktree", "move", wt(4), moved)
	for _, ref := range []string{"a1", "a3", "a4"} {
		fx.h.ok("attempt", "clean", ref)
	}
	if list := gitIn(t, fx.repo, "worktree", "list"); strings.Contains(list, "t1-a1") || !strings.Contains(list, "t2-a2") || !strings.Contains(list, "t3-a3") {
		t.Fatalf("want only the record of a1 gone: %s", list)
	}
	gitIn(t, moved, "status", "--short")
	if err := os.Rename(away, wt(2)); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt(2), "status", "--short")
}

func TestCleanRefusesUnreachableCommits(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	wt := fx.h.worktree("t1-a1")
	for _, args := range [][]string{
		{"checkout", "-q", "--detach"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "lost"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", wt}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v: %s", args, err, out)
		}
	}
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 3 || !strings.Contains(errOut, "1 commit") || !strings.Contains(errOut, "--discard") {
		t.Fatalf("clean code=%d stderr=%q", code, errOut)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree removed: %v", err)
	}
	fx.h.ok("attempt", "clean", "--discard", "a1")
}

func TestAReaderAttemptHasNoBranchToKeepOrContinue(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	ctx := context.Background()
	st := openStore(t, fx.h)
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: 1, Reader: true, Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EndAttempt(ctx, a.ID, state.AttemptFailed, "launch"); err != nil {
		t.Fatal(err)
	}
	if out := fx.h.ok("attempt", "clean", "a1"); strings.Contains(out, "is kept") || strings.Contains(out, "branch -D") {
		t.Fatalf("clean = %q", out)
	}
	_, errOut, code := fx.h.run("attempt", "start", "--continue", "a1", "--prompt-file", fx.brief, "t1")
	if code != 2 || !strings.Contains(errOut, "attempt a1 is a reader and has no branch to continue") {
		t.Fatalf("continue code=%d stderr=%q", code, errOut)
	}
}
