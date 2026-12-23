//go:build linux

package cli_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

func memoryFile(t *testing.T, group string, oom, kills int) {
	t.Helper()
	next := filepath.Join(group, "memory.events.next")
	put(t, next, fmt.Sprintf("low 0\nhigh 0\nmax 9\noom %d\noom_kill %d\noom_group_kill 0\n", oom, kills))
	if err := os.Rename(next, filepath.Join(group, "memory.events")); err != nil {
		t.Fatal(err)
	}
}

func fakeWorker(t *testing.T, fx *attemptFixture) (base, group string, p fakeProc) {
	t.Helper()
	pid := fx.rt.lastPID()
	marker, err := luvus.ProcStartMarker(pid)
	if err != nil {
		t.Fatal(err)
	}
	base = t.TempDir()
	p = fakeProc{dir: filepath.Join(base, "proc")}
	fleetID := filepath.Base(filepath.Dir(fx.h.worktree("t1-a1")))
	group = filepath.Join(base, "hand-workers.slice", groupUnit(fleetID, 1, pid, marker))
	p.add(t, group, pid, 34816, "claude", "200")
	old := *cli.ProcRoot
	t.Cleanup(func() { *cli.ProcRoot = old })
	*cli.ProcRoot = p.dir
	return base, group, p
}

func memoryEventCounts(t *testing.T, st *state.Store) []string {
	t.Helper()
	events, err := st.EventsAfter(context.Background(), 0, []string{"attempt.memory"}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var counts []string
	for _, e := range events {
		count, _, _ := strings.Cut(strings.TrimPrefix(e.Detail, "a1: "), " ")
		counts = append(counts, count)
	}
	return counts
}

func TestTheWatcherSaysEachMemoryKillOfAWorkerOnce(t *testing.T) {
	ctx := context.Background()
	fx := newAttemptFixture(t)
	fx.start()
	_, group, p := fakeWorker(t, fx)
	fleetID := filepath.Base(filepath.Dir(fx.h.worktree("t1-a1")))
	st := openStore(t, fx.h)
	a, err := st.Attempt(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	count := cli.MemoryCounter(fleetID, st)
	read := func(want ...string) {
		t.Helper()
		count([]state.Attempt{a})
		if got := memoryEventCounts(t, st); !slices.Equal(got, want) {
			t.Fatalf("attempt.memory counts = %v, want %v", got, want)
		}
	}
	read()
	memoryFile(t, group, 0, 0)
	read()

	other := filepath.Join(filepath.Dir(group), groupUnit(fleetID, 2, a.PID, a.StartMarker))
	p.add(t, other, a.PID, 34816, "claude", "200")
	memoryFile(t, other, 1, 4)
	read()
	p.add(t, group, a.PID, 34816, "claude", "200")
	remote := a
	remote.RunnerID = 1
	memoryFile(t, group, 1, 3)
	count([]state.Attempt{remote})
	if got := memoryEventCounts(t, st); len(got) != 0 {
		t.Fatalf("an attempt on a runner got %v", got)
	}

	read("3")
	read("3")
	count = cli.MemoryCounter(fleetID, st)
	read("3")
	memoryFile(t, group, 1, 1)
	read("3")
	memoryFile(t, group, 1, 3)
	read("3")
	memoryFile(t, group, 2, 6)
	read("3", "6")

	if last, err := st.LastAttemptEvent(ctx, 1); err != nil || last == "attempt.memory" {
		t.Fatalf("the newest attempt event = %q %v, want the one before the kills", last, err)
	}
	for _, kinds := range [][]string{state.WakeKinds, state.AlertEventKinds} {
		if events, err := st.WakeEventsAfter(ctx, 0, kinds, 10); err != nil || len(events) != 0 {
			t.Fatalf("events that wake or alert = %v %v", events, err)
		}
	}

	switched := a.Terminal
	switched.PID, switched.StartMarker = 7777, "8"
	a, err = st.AttemptSwitched(ctx, 1, switched, "model", "sonnet", "low", false)
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(filepath.Dir(group), groupUnit(fleetID, 1, 7777, "8"))
	p.add(t, next, 7777, 34816, "claude", "200")
	memoryFile(t, next, 3, 1)
	read("3", "6", "1")
}

func TestOnlyAnAgentThatTheLimitKilledSaysSo(t *testing.T) {
	const killed = "probably ended by the system, the workers' memory limit was reached"
	for _, tc := range []struct {
		name   string
		moved  bool
		detail map[string]any
		says   bool
	}{
		{name: "killed while the count moved", moved: true, detail: map[string]any{"exit_code": nil, "signal": "SIGKILL"}, says: true},
		{name: "killed while the count stood", detail: map[string]any{"exit_code": nil, "signal": "SIGKILL"}},
		{name: "its own exit code", moved: true, detail: map[string]any{"exit_code": 137, "signal": nil}},
		{name: "asked to end", moved: true, detail: map[string]any{"exit_code": nil, "signal": "SIGTERM"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			fx.start()
			_, group, _ := fakeWorker(t, fx)
			slice := filepath.Dir(group)
			memoryFile(t, slice, 1, 1)
			memoryFile(t, group, 1, 1)
			setWait(t, cli.PreemptEvery, 20*time.Millisecond)
			stop := startWatch(t, fx, "--every", "1h")
			defer stop()
			st := openStore(t, fx.h)
			eventually(t, func() bool { return len(memoryEventCounts(t, st)) >= 1 })
			memoryFile(t, group, 1, 2)
			eventually(t, func() bool { return len(memoryEventCounts(t, st)) >= 2 })

			if tc.moved {
				var bumps atomic.Int32
				done := make(chan struct{})
				finished := make(chan struct{})
				go func() {
					defer close(finished)
					tick := time.NewTicker(2 * time.Millisecond)
					defer tick.Stop()
					for {
						select {
						case <-done:
							return
						case <-tick.C:
							n := int(bumps.Add(1)) + 1
							memoryFile(t, slice, n, n)
						}
					}
				}()
				defer func() {
					close(done)
					<-finished
				}()
				eventually(t, func() bool { return bumps.Load() > 3 })
			}

			var term *fakeTerm
			fx.rt.mu.Lock()
			for _, x := range fx.rt.terms {
				if x.label == "hand-a1" {
					term = x
				}
			}
			fx.rt.mu.Unlock()
			if term == nil {
				t.Fatal("no terminal for a1")
			}
			if err := term.cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			eventually(t, func() bool { return exited(term) })
			fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": term.pane, "terminal_id": term.id, "server_generation": fx.rt.srv.Generation(), "detail": tc.detail})
			var a state.Attempt
			eventually(t, func() bool {
				var err error
				a, err = st.Attempt(context.Background(), 1)
				return err == nil && !a.Live()
			})
			if a.Status != state.AttemptExited || strings.Contains(a.Reason, killed) != tc.says {
				t.Fatalf("attempt = %s %q, want exited and says the limit: %v", a.Status, a.Reason, tc.says)
			}
		})
	}
}

func TestAnOldReadingOfTheSliceGivesNoExitReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                 string
		round, settle, slept time.Duration
		says                 bool
	}{
		{name: "an ordinary round", settle: 4 * time.Second, says: true},
		{name: "the next round came first", round: 5 * time.Second, settle: time.Second, says: true},
		{name: "a gap without rounds", settle: 17 * time.Second},
		{name: "a slow round", round: 30 * time.Second, settle: time.Second},
		{name: "the machine slept", settle: 4 * time.Second, slept: 8 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			at, slice := time.Now(), t.TempDir()
			sample, reached := cli.SliceReadings(slice)
			memoryFile(t, slice, 1, 1)
			sample(at)
			at = at.Add(5 * time.Second)
			sample(at)
			memoryFile(t, slice, 2, 2)
			if tc.round != 0 {
				at = at.Add(tc.round)
				sample(at)
			}
			at = at.Add(tc.settle)
			if tc.slept != 0 {
				at = cli.WallJumped(t, at, tc.slept)
			}
			if got := reached(at); got != tc.says {
				t.Fatalf("reached = %v, want %v", got, tc.says)
			}
		})
	}
}

func TestRunSaysThatTheLimitEndedAProcessOfTheWorker(t *testing.T) {
	const line = "hand run: the workers' memory limit ended a process of this worker while this command ran; run less at once\n"
	events := func(oom, kills int) string {
		return fmt.Sprintf(`printf 'oom %d\noom_kill %d\n'`, oom, kills)
	}
	kill := events(1, 1) + ` >"$1/memory.events"; ` + events(1, 1) + ` >"$2/memory.events"; `
	for _, tc := range []struct {
		name, script  string
		outside, bare bool
		had, code     int
		says          bool
	}{
		{name: "failed after a kill", script: kill + "exit 1", code: 1, says: true},
		{name: "killed itself after a kill", script: kill + "kill -9 $$", code: 137, says: true},
		{name: "ended well after a kill", script: kill + "exit 0"},
		{name: "failed without a kill", script: "exit 1", code: 1},
		{name: "the machine ran out, not the limit", script: events(0, 1) + ` >"$1/memory.events"; ` + events(0, 1) + ` >"$2/memory.events"; exit 1`, code: 1},
		{name: "the count fell", had: 2, script: events(1, 1) + ` >"$1/memory.events"; ` + events(1, 1) + ` >"$2/memory.events"; exit 1`, code: 1},
		{name: "the group is gone", script: kill + `rm -r "$1"; exit 1`, code: 1},
		{name: "not in a worker's group", script: kill + "exit 1", outside: true, code: 1},
		{name: "no memory controller", script: kill + "exit 1", bare: true, code: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			slice := filepath.Join(base, "hand-workers.slice")
			group := filepath.Join(slice, groupUnit(sweepFleet, 1, 4242, "998877"))
			if err := os.MkdirAll(group, 0o755); err != nil {
				t.Fatal(err)
			}
			if !tc.bare {
				memoryFile(t, slice, 0, 0)
				memoryFile(t, group, 0, tc.had)
			}
			own := inWorkerGroup(t, base)
			if tc.outside {
				put(t, own, "0::/user.slice/app.slice/terminal.scope\n")
			}
			old := *cli.ProcRoot
			t.Cleanup(func() { *cli.ProcRoot = old })
			*cli.ProcRoot = filepath.Join(base, "proc")
			h := newHarness(t)
			out, errOut, code := h.run("run", "--", "sh", "-c", "echo out; "+tc.script, "sh", group, slice)
			if code != tc.code || out != "out\n" {
				t.Fatalf("exit %d with %q, want %d with the command's output: %s", code, out, tc.code, errOut)
			}
			if said := strings.Contains(errOut, line); said != tc.says {
				t.Fatalf("stderr = %q, want the line: %v", errOut, tc.says)
			}
		})
	}
}
