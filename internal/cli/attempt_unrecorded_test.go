package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/proc"
)

const (
	refuseRunning = `CREATE TRIGGER no_running BEFORE UPDATE OF status ON attempt WHEN NEW.status = 'running' BEGIN SELECT RAISE(ABORT, 'no room for running'); END`
	refuseFailed  = `CREATE TRIGGER no_failed BEFORE UPDATE OF status ON attempt WHEN NEW.status = 'failed' BEGIN SELECT RAISE(ABORT, 'no room for failed'); END`
	refuseRows    = `DROP TRIGGER IF EXISTS no_running; DROP TRIGGER IF EXISTS no_failed`
)

var unrecordedStart = []string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file"}

func liveWorkers(fx *attemptFixture) int {
	n := 0
	for _, w := range recordedWorkers(filepath.Join(fx.h.vars["PATH"], "pids")) {
		if workerAlive(w.pid, w.marker) {
			n++
		}
	}
	return n
}

func TestAStartThatFailsLeavesNoWorkerAndCanBeRepeated(t *testing.T) {
	t.Parallel()
	blockWorktree := func(t *testing.T, fx *attemptFixture) {
		wt := fx.h.worktree("t1-a1")
		if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(wt, []byte("in the way"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	refuseTerminal := func(t *testing.T, fx *attemptFixture) {
		fx.rt.set(func(rt *fakeRuntime) { rt.createFail, rt.createFails = "invalid_request", 1 })
	}
	for _, tc := range []struct {
		name     string
		refuse   []string
		setup    func(t *testing.T, fx *attemptFixture)
		keepTree bool
	}{
		{"the worktree is not made and the failure is not recorded", []string{refuseFailed}, blockWorktree, false},
		{"the terminal is refused and the failure is not recorded", []string{refuseFailed}, refuseTerminal, false},
		{"the terminal is refused", nil, refuseTerminal, false},
		{"the pane is not recorded", []string{refuseRunning}, nil, true},
		{"neither the pane nor the failure is recorded", []string{refuseRunning, refuseFailed}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			for _, trigger := range tc.refuse {
				secretSQL(t, fx.h.home, trigger)
			}
			if tc.setup != nil {
				tc.setup(t, fx)
			}
			_, errOut, code := fx.h.run(append(unrecordedStart, fx.brief, "t1")...)
			if code == 0 {
				t.Fatal("start succeeded")
			}
			has(t, "error", errOut, "no worker runs", "hand attempt start")
			eventually(t, func() bool { return liveWorkers(fx) == 0 })
			if _, err := os.Stat(fx.h.worktree("t1-a1")); tc.keepTree && err != nil {
				t.Fatalf("the worktree a worker ran in is gone: %v", err)
			}
			if slices.Contains(tc.refuse, refuseFailed) {
				fx.h.ok("attempt", "list")
				if _, errOut, code := fx.h.run(append(unrecordedStart, fx.brief, "t1")...); code == 0 || strings.Contains(errOut, "already has live attempt") {
					t.Fatalf("start while the database still refuses: exit %d, %q", code, errOut)
				}
			}
			secretSQL(t, fx.h.home, refuseRows)
			if out := fx.start(); field(out, "attempt") != "a2" {
				t.Fatalf("second start = %q", out)
			}
			eventually(t, func() bool { return liveWorkers(fx) == 1 })
		})
	}
}

func TestAStartThatCannotStopItsWorkerKeepsTheTask(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("only a Linux zombie stands in for a root process that no signal ends")
	}
	fx := newAttemptFixture(t)
	dead := exec.Command("true")
	proc.NewGroup(dead)
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dead.Wait() })
	marker, err := luvus.ProcStartMarker(dead.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return zombie(dead.Process.Pid) })
	if err := os.MkdirAll(filepath.Join(fx.h.home, "locks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.h.home, "locks", "a1.noworker"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fx.rt.srv.Handle("terminal.backend.create", func(params json.RawMessage) (any, error) {
		res, err := fx.rt.create(params)
		if wire, ok := res.(map[string]any); ok {
			wire["root_process"] = map[string]any{"pid": dead.Process.Pid, "start_marker": marker}
		}
		return res, err
	})
	secretSQL(t, fx.h.home, refuseRunning)
	_, errOut, code := fx.h.run(append(unrecordedStart, fx.brief, "t1")...)
	if code == 0 {
		t.Fatal("start succeeded")
	}
	has(t, "error", errOut, "a1 may still run", "do not start another", "end process "+strconv.Itoa(dead.Process.Pid))
	secretSQL(t, fx.h.home, refuseRows)
	fx.rt.srv.Handle("terminal.backend.create", fx.rt.create)
	if out, errOut, code := fx.h.run(append(unrecordedStart, fx.brief, "t1")...); code != 3 || !strings.Contains(errOut, "already has live attempt a1") {
		t.Fatalf("second start: exit %d, %q %q", code, out, errOut)
	}
}

func TestNoCheckEndsAnAttemptWhoseStartStillRuns(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	in, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	fx.rt.set(func(rt *fakeRuntime) { rt.onCreate = func(createCall) { close(in); <-gate } })
	started := make(chan struct{})
	go func() { defer close(started); fx.h.run(append(unrecordedStart, fx.brief, "t1")...) }()
	<-in
	secretSQL(t, fx.h.home, `UPDATE attempt SET created_at='2020-01-01T00:00:00Z'`)
	if show := fx.h.ok("attempt", "show", "a1"); field(show, "status") != "launching" {
		t.Fatalf("a check during the start left %q", show)
	}
	var out bytes.Buffer
	errOut := &syncBuffer{}
	stopped := make(chan int, 1)
	go func() { stopped <- cli.Run([]string{"attempt", "stop", "a1"}, fx.h.env(&out, errOut)) }()
	eventually(t, func() bool {
		return strings.Contains(errOut.String(), "waiting for the command that starts or changes a1")
	})
	release()
	<-started
	if code := <-stopped; code != 0 {
		t.Fatalf("stop: exit %d, %q", code, errOut.String())
	}
}

func TestAContinueThatFailsCanBeRepeated(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	secretSQL(t, fx.h.home, refuseRunning)
	again := []string{"attempt", "start", "--continue", "a1", "--prompt-file", fx.brief, "t1"}
	if _, _, code := fx.h.run(again...); code == 0 {
		t.Fatal("start succeeded")
	}
	secretSQL(t, fx.h.home, refuseRows)
	if out := fx.h.ok(again...); field(out, "attempt") != "a3" {
		t.Fatalf("second start = %q", out)
	}
	if _, err := os.Stat(fx.h.worktree("t1-a2")); err != nil {
		t.Fatalf("the worktree of the failed attempt is gone: %v", err)
	}
}

func TestAnActionThatHappenedIsNotReportedAsFailed(t *testing.T) {
	t.Parallel()
	refuseEvent := func(kind string) string {
		return `CREATE TRIGGER no_event BEFORE INSERT ON event WHEN NEW.kind = '` + kind + `' BEGIN SELECT RAISE(ABORT, 'no room'); END`
	}
	t.Run("start", func(t *testing.T) {
		t.Parallel()
		fx := newAttemptFixture(t)
		fx.rt.set(func(rt *fakeRuntime) {
			rt.screen, rt.revision, rt.afterScreen = trustScreen(fx.h.worktree("t1-a1")), 4, "> \n"
		})
		secretSQL(t, fx.h.home, refuseEvent("attempt.keys"))
		out := fx.startAgy()
		has(t, "output", out, "trust: accepted", "a1 runs", "do not start it again")
	})
	for _, tc := range []struct {
		name, kind, words string
		args              []string
	}{
		{"send", "attempt.sent", "do not send it again", []string{"attempt", "send", "--text", "go on", "a1"}},
		{"keys", "attempt.keys", "do not press them again", []string{"attempt", "keys", "--revision", "0", "a1", "enter"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			fx.start()
			secretSQL(t, fx.h.home, refuseEvent(tc.kind))
			has(t, "output", fx.h.ok(tc.args...), tc.words)
		})
	}
}

func TestAStartOnAReadOnlyDatabaseSaysWhetherAWorkerRuns(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not refuse this user a write")
	}
	for _, tc := range []struct {
		name, words string
		live        bool
		code        int
	}{
		{"no worker", "started no worker", false, 1},
		{"a worker", "already has live attempt a1", true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			if tc.live {
				fx.start()
			}
			chmod(t, filepath.Join(fx.h.home, "hand.db"), 0o444)
			_, errOut, code := fx.h.run(append(unrecordedStart, fx.brief, "t1")...)
			if code != tc.code {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			has(t, "error", errOut, tc.words)
		})
	}
}
