//go:build unix

package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/update"
)

func TestTheWrappersVersionCallDiesWithTheWorkersGroup(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	if err := os.MkdirAll(h.worktree("t1-a1"), 0o700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	claude, pidFile := filepath.Join(bin, "claude"), filepath.Join(bin, "pid")
	if err := fakebin.WriteExecutable(claude, []byte("#!/bin/sh\necho $$ >'"+pidFile+"'\nexec sleep 300\n")); err != nil {
		t.Fatal(err)
	}
	wrapper := exec.Command(os.Args[0], "attempt", "_exec", "--root", h.vars["SECONDHAND_HOME"], "--dir", filepath.Join(h.home, "scratch", "t1-a1"), "--claude-skip-bypass-warning", "--", claude, "prompt")
	wrapper.Env = environment(os.Environ(), "HAND_TEST_AS_HAND=1", "SECONDHAND_HOME="+h.vars["SECONDHAND_HOME"])
	proc.NewGroup(wrapper)
	if err := wrapper.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() {
		killGroup(wrapper)
		_ = wrapper.Wait()
	})
	t.Cleanup(stop)
	var version int
	eventually(t, func() bool {
		b, _ := os.ReadFile(pidFile)
		version, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return version > 0
	})
	t.Cleanup(func() {
		if t.Failed() {
			reapPID(version)
		}
	})
	stop()
	eventually(t, func() bool { return !alive(version) })
}

func fakeProcess(t *testing.T, script, pidFile string) (int, string) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	marker, err := luvus.ProcStartMarker(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	writePID(t, pidFile, cmd.Process.Pid, marker, selfExe(t))
	return cmd.Process.Pid, marker
}

func running(pid int, marker string) bool {
	m, err := luvus.ProcStartMarker(pid)
	return err == nil && m == marker
}

func TestBoardStopStopsTheBoard(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	path := filepath.Join(h.vars["SECONDHAND_HOME"], "board.pid")
	pid, marker := fakeProcess(t, "exec sleep 60", path)
	out := h.ok("board", "stop")
	if field(out, "board") != "stopped" || !strings.Contains(out, "hand watch stop") {
		t.Fatalf("out = %q", out)
	}
	if running(pid, marker) {
		t.Fatalf("process %d survived", pid)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("board.pid kept: %v", err)
	}
}

func TestBoardStopLeavesAProcessThatIgnoresTerm(t *testing.T) {
	old := *cli.UpdateGrace
	*cli.UpdateGrace = 300 * time.Millisecond
	t.Cleanup(func() { *cli.UpdateGrace = old })
	h := newHarness(t)
	path := filepath.Join(h.vars["SECONDHAND_HOME"], "board.pid")
	pid, marker := fakeProcess(t, "trap '' TERM; while :; do sleep 1; done", path)
	_, errOut, code := h.run("board", "stop")
	if code != 3 || !strings.Contains(errOut, "still alive") || !running(pid, marker) {
		t.Fatalf("board stop = %d %q alive=%v", code, errOut, running(pid, marker))
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("board.pid: %v", err)
	}
}

func TestWatchStopStopsOnlyThisFleetsWatcher(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init", h.home)
	path := filepath.Join(h.home, "watch.pid")
	pid, marker := fakeProcess(t, "exec sleep 60", path)
	out := h.ok("watch", "stop")
	if field(out, "watcher") != "stopped" || !strings.Contains(out, "Start it again with `hand watch`") || strings.Contains(out, "30 seconds") {
		t.Fatalf("out = %q", out)
	}
	if running(pid, marker) {
		t.Fatalf("process %d survived", pid)
	}
}

func TestWatchStopWarnsWhileTheBoardRuns(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init", h.home)
	forget, err := update.WritePID(filepath.Join(h.vars["SECONDHAND_HOME"], "board.pid"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(forget)
	pid, marker := fakeProcess(t, "exec sleep 60", filepath.Join(h.home, "watch.pid"))
	out := h.ok("watch", "stop")
	if field(out, "watcher") != "stopped" || !strings.Contains(out, "within 30 seconds") || !strings.Contains(out, "`hand board stop` first, then `hand watch stop`") {
		t.Fatalf("out = %q", out)
	}
	if running(pid, marker) {
		t.Fatalf("process %d survived", pid)
	}
}

func TestCleanEndsShellsThatIgnoreTermAtTheSameTime(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	said := t.TempDir()
	var shells []string
	for _, name := range []string{"one", "two", "three"} {
		term, err := fx.rt.spawn(fx.h.worktree("t1-a1"), "", []string{"/bin/sh", "-c", `trap ': > "$0.term"' TERM; : > "$0.ready"; while :; do sleep 1; done`, filepath.Join(said, name)})
		if err != nil {
			t.Fatal(err)
		}
		shells = append(shells, term.id)
	}
	eventually(t, func() bool {
		ready, _ := filepath.Glob(filepath.Join(said, "*.ready"))
		return len(ready) == len(shells)
	})
	fx.h.ok("attempt", "clean", "a1")
	var first, last time.Time
	for i, name := range []string{"one", "two", "three"} {
		info, err := os.Stat(filepath.Join(said, name+".term"))
		if err != nil {
			t.Fatal(err)
		}
		if at := info.ModTime(); i == 0 {
			first, last = at, at
		} else if at.Before(first) {
			first = at
		} else if at.After(last) {
			last = at
		}
		if !fx.rt.isClosed(shells[i]) {
			t.Errorf("the terminal of shell %s was not closed", name)
		}
	}
	if apart := last.Sub(first); apart >= *cli.StopGrace {
		t.Fatalf("the shells were asked to end %s apart, so clean waited for one after the other", apart)
	}
}
