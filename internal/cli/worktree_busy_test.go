package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/gitcfg"
)

func TestABusyWorktreeLockIsNotReadAsABrokenWorktree(t *testing.T) {
	fx := newAttemptFixture(t)
	endAttempts(fx, 1)
	orphan := scratchOf(fx.h, "t5-a8")
	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	old := fx.h.clock().Add(-8 * day)
	if err := os.Chtimes(orphan, old, old); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(fx.repo, ".git", "hand-worktrees.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if held, err := flock.Lock(lock, false); err != nil || !held {
		t.Fatalf("lock = %v, %v", held, err)
	}
	wait := gitcfg.WorktreeWait
	gitcfg.WorktreeWait = 0
	defer func() { gitcfg.WorktreeWait = wait }()

	stop := startWatch(t, fx, "--every", "20ms")
	eventually(t, func() bool { return !exists(orphan) })
	stop()
	if got := retentionEvents(t, fx); got != "" {
		t.Fatalf("events = %q", got)
	}

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, marks := t.TempDir(), t.TempDir()
	seen, again, freed := filepath.Join(marks, "seen"), filepath.Join(marks, "again"), filepath.Join(marks, "freed")
	fakebin.Install(t, bin, "git", "heldgit", map[string]string{"git": git, "seen": seen, "again": again, "freed": freed})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for !exists(again) {
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
		_ = lock.Close()
		_ = os.WriteFile(freed, nil, 0o600)
	}()
	out, errOut, code := fx.h.run("init")
	close(done)
	<-stopped
	if code == 0 || !strings.Contains(out+errOut, "hand-worktrees.lock") {
		t.Fatalf("init = %d, out %q, err %q", code, out, errOut)
	}
}

func heldGitMain(args []string) int {
	p := fakebin.Params()
	if slices.Contains(args, "--git-common-dir") && os.Mkdir(p["seen"], 0o700) != nil {
		_ = os.WriteFile(p["again"], nil, 0o600)
		for end := time.Now().Add(30 * time.Second); !exists(p["freed"]) && time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
		}
	}
	cmd := exec.Command(p["git"], args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return 1
	}
	return 0
}
