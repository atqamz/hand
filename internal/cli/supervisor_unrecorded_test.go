package cli_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/proc"
)

const (
	refuseSupRunning = `CREATE TRIGGER no_sup_running BEFORE UPDATE OF status ON supervisor WHEN NEW.status = 'running' BEGIN SELECT RAISE(ABORT, 'no room for running'); END`
	refuseSupFailed  = `CREATE TRIGGER no_sup_failed BEFORE UPDATE OF status ON supervisor WHEN NEW.status = 'failed' BEGIN SELECT RAISE(ABORT, 'no room for failed'); END`
	refuseSupRows    = `DROP TRIGGER IF EXISTS no_sup_running; DROP TRIGGER IF EXISTS no_sup_failed`
)

var unrecordedSupervisor = []string{"supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low"}

func liveTerminals(rt *fakeRuntime) int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	n := 0
	for _, term := range rt.terms {
		if !exited(term) {
			n++
		}
	}
	return n
}

func TestASupervisorStartThatFailsLeavesNoneAndCanBeRepeated(t *testing.T) {
	refuseTerminal := func(rt *fakeRuntime) { rt.createFail, rt.createFails = "invalid_request", 1 }
	for _, tc := range []struct {
		name   string
		refuse []string
		setup  func(rt *fakeRuntime)
	}{
		{"the terminal is refused and the failure is not recorded", []string{refuseSupFailed}, refuseTerminal},
		{"the terminal is refused", nil, refuseTerminal},
		{"the pane is not recorded", []string{refuseSupRunning}, nil},
		{"neither the pane nor the failure is recorded", []string{refuseSupRunning, refuseSupFailed}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, rt := newSupervisorFixture(t)
			for _, trigger := range tc.refuse {
				secretSQL(t, h.home, trigger)
			}
			if tc.setup != nil {
				rt.set(tc.setup)
			}
			_, errOut, code := h.run(unrecordedSupervisor...)
			if code == 0 {
				t.Fatal("start succeeded")
			}
			has(t, "error", errOut, "no supervisor runs: s1 did not start", "run `hand supervisor start` again")
			eventually(t, func() bool { return liveTerminals(rt) == 0 })
			if slices.Contains(tc.refuse, refuseSupFailed) {
				h.ok("attempt", "list")
				_, errOut, code := h.run(unrecordedSupervisor...)
				if code == 0 {
					t.Fatal("start while the database still refuses succeeded")
				}
				has(t, "error", errOut, "no room for failed")
			}
			secretSQL(t, h.home, refuseSupRows)
			has(t, "second start", h.ok(unrecordedSupervisor...), "supervisor: s2", "status: running")
			eventually(t, func() bool { return liveTerminals(rt) == 1 })
		})
	}
}

func TestASupervisorStartThatMayHaveLeftOneRefusesAnother(t *testing.T) {
	until := regexp.MustCompile(`Hand fails it after \d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ`)
	refused := func(t *testing.T, h *harness) {
		t.Helper()
		_, errOut, code := h.run(unrecordedSupervisor...)
		if code != 3 || !until.MatchString(errOut) {
			t.Fatalf("second start: exit %d, %q", code, errOut)
		}
		has(t, "second start", errOut, "supervisor s1 is already live: its start did not finish")
	}
	t.Run("luvus gives no answer", func(t *testing.T) {
		h, rt := newSupervisorFixture(t)
		rt.set(func(rt *fakeRuntime) { rt.createFail, rt.createFails = "drop", 1 })
		_, errOut, code := h.run(unrecordedSupervisor...)
		if code == 0 {
			t.Fatal("start succeeded")
		}
		has(t, "error", errOut, "a supervisor may run as s1 in the terminal hand-supervisor, so do not start another")
		refused(t, h)
	})
	t.Run("the answer is lost after the terminal started", func(t *testing.T) {
		h, rt := newSupervisorFixture(t)
		rt.srv.Handle("terminal.backend.create", func(params json.RawMessage) (any, error) {
			_, _ = rt.create(params)
			return nil, fakeuhp.Drop
		})
		rt.srv.Handle("terminal.backend.inventory", func(json.RawMessage) (any, error) {
			return nil, fakeuhp.Fail{Code: "internal", Message: "no list"}
		})
		if _, _, code := h.run(unrecordedSupervisor...); code == 0 || liveTerminals(rt) != 1 {
			t.Fatalf("start: exit %d, %d live terminals", code, liveTerminals(rt))
		}
		rt.srv.Handle("terminal.backend.create", rt.create)
		refused(t, h)
		h.advance(3 * time.Minute)
		refused(t, h)
		rt.srv.Handle("terminal.backend.inventory", rt.inventory)
		has(t, "start once the terminal can be closed", h.ok(unrecordedSupervisor...), "supervisor: s2")
		eventually(t, func() bool { return liveTerminals(rt) == 1 })
	})
	t.Run("the process cannot be stopped", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("only a Linux zombie stands in for a root process that no signal ends")
		}
		setWait(t, cli.StopGrace, 50*time.Millisecond)
		setWait(t, cli.KillGrace, 50*time.Millisecond)
		h, rt := newSupervisorFixture(t)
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
		if err := os.MkdirAll(filepath.Join(h.home, "locks"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(h.home, "locks", "s1.noworker"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		rt.srv.Handle("terminal.backend.create", func(params json.RawMessage) (any, error) {
			res, err := rt.create(params)
			if wire, ok := res.(map[string]any); ok {
				wire["root_process"] = map[string]any{"pid": dead.Process.Pid, "start_marker": marker}
			}
			return res, err
		})
		secretSQL(t, h.home, refuseSupRunning)
		_, errOut, code := h.run(unrecordedSupervisor...)
		if code == 0 {
			t.Fatal("start succeeded")
		}
		has(t, "error", errOut, "s1 may still run, do not start another", "end process "+strconv.Itoa(dead.Process.Pid), "hand supervisor show")
		secretSQL(t, h.home, refuseSupRows)
		rt.srv.Handle("terminal.backend.create", rt.create)
		refused(t, h)
	})
}

func TestASwitchThatMayHaveStartedTheNextSaysWhenToResume(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	codexCache(t, h)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status, rt.createFail, rt.createFails = "idle", "drop", 1 })
	_, errOut, code := h.run("supervisor", "switch", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low")
	if code == 0 {
		t.Fatal("switch succeeded")
	}
	has(t, "error", errOut, "supervisor s2 stays launching", "once Hand has failed s2, continue s1 with `hand supervisor resume`")
	if _, errOut, code := h.run("supervisor", "resume"); code != 3 || liveTerminals(rt) != 0 {
		t.Fatalf("early resume: exit %d, %d terminals, %q", code, liveTerminals(rt), errOut)
	}
	h.advance(3 * time.Minute)
	has(t, "resume", h.ok("supervisor", "resume"), "supervisor: s3", "harness: claude")
	eventually(t, func() bool { return liveTerminals(rt) == 1 })
}

func TestASupervisorStartThatRunsButCannotRecordItsScreenSaysSo(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	secretSQL(t, h.home, `CREATE TRIGGER no_keys BEFORE INSERT ON event WHEN NEW.kind = 'supervisor.keys' BEGIN SELECT RAISE(ABORT, 'no room'); END`)
	has(t, "start", startAgySupervisor(t, h, rt), "status: running", "trust: accepted", "s1 runs and its launch screen was checked", "do not start another")
	if _, errOut, code := h.run(unrecordedSupervisor...); code != 3 || liveTerminals(rt) != 1 {
		t.Fatalf("second start: exit %d, %d terminals, %q", code, liveTerminals(rt), errOut)
	}
}

func TestASupervisorStartOnAReadOnlyDatabaseSaysWhetherOneRuns(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not refuse this user a write")
	}
	for _, tc := range []struct {
		name, words, next string
		live, ended       bool
		code              int
	}{
		{"none", "so Hand started no supervisor", "then run `hand supervisor start` again", false, false, 1},
		{"one", "supervisor s1 is already live", "", true, false, 3},
		{"the one before ended", "so Hand started no supervisor", "then run `hand supervisor start` again", true, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, rt := newSupervisorFixture(t)
			if tc.live {
				startClaudeSupervisor(h)
			}
			if tc.ended {
				rt.exitAll()
			}
			chmod(t, filepath.Join(h.home, "hand.db"), 0o444)
			_, errOut, code := h.run(unrecordedSupervisor...)
			if code != tc.code {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			has(t, "error", errOut, tc.words, tc.next)
			want := 0
			if tc.live && !tc.ended {
				want = 1
			}
			if n := liveTerminals(rt); n != want {
				t.Fatalf("%d live terminals, want %d", n, want)
			}
		})
	}
}
