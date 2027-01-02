package cli_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atqamz/hand/internal/flock"
)

func TestOnlyTheLockFilesOfCleanedAttemptsGo(t *testing.T) {
	fx := newAttemptFixture(t)
	lock := func(name string) string { return filepath.Join(fx.h.home, "locks", name) }
	write := func(names ...string) {
		for _, name := range names {
			if err := os.WriteFile(lock(name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	mustExist(t, lock("a1.lock"), true)
	fx.h.ok("attempt", "clean", "a1")
	mustExist(t, lock("a1.lock"), false)

	for _, args := range [][]string{{"attempt", "stop", "a1"}, {"attempt", "keys", "--revision", "1", "a1", "Enter"}, {"attempt", "clean", "a1"}} {
		if _, errOut, code := fx.h.run(args...); code != 3 {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut)
		}
		mustExist(t, lock("a1.lock"), false)
	}

	fx.h.ok("task", "add", "app", "Task 2")
	fx.h.ok("task", "start", "t2")
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2")
	fx.h.ok("attempt", "stop", "a2")
	kept := []string{"a2.lock", "a01.lock", "a999.lock", "a1.noworker", "gc.lock", "inbox.lock", "supervisor.lock", "a1.lock.bak", "a1"}
	write(kept...)
	stay := func() {
		t.Helper()
		for _, name := range kept {
			mustExist(t, lock(name), true)
		}
	}

	write("a1.lock")
	held, ok, err := flock.Take(lock("a1.lock"), false)
	if !ok || err != nil {
		t.Fatalf("take = %v, %v", ok, err)
	}
	fx.h.ok("init")
	mustExist(t, lock("a1.lock"), true)
	stay()
	if err := flock.Release(held); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("init")
	mustExist(t, lock("a1.lock"), false)
	stay()

	write("a1.lock")
	stop := startWatch(t, fx, "--every", "20ms")
	eventually(t, func() bool { return !exists(lock("a1.lock")) })
	stop()
	stay()
}
