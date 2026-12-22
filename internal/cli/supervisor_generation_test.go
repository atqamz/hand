package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

func writeGeneration(t *testing.T, h *harness, generation string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.vars["SECONDHAND_HOME"], "board.generation"), []byte(generation+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func liveGeneration(t *testing.T, pid int) string {
	t.Helper()
	marker, err := luvus.ProcStartMarker(pid)
	if err != nil {
		t.Fatalf("start marker of %d: %v", pid, err)
	}
	return fmt.Sprintf("%d %s", pid, marker)
}

func holdProcess(t *testing.T) int {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "HAND_TEST_HOLD=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

func watchGeneration(home string) string {
	b, _ := os.ReadFile(filepath.Join(home, "watch.generation"))
	return strings.TrimSpace(string(b))
}

func TestADeadGenerationAdoptsTheLiveBoardAndClosesTheSupervisorPane(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	term := rt.terms[0]
	dead := "2147483646 stale-marker"
	live := liveGeneration(t, os.Getpid())
	writeGeneration(t, h, dead)
	h.vars["HAND_GENERATION"] = dead
	writeGeneration(t, h, live)
	out := h.ok("supervisor", "stop")
	has(t, "stop", out, "supervisor: s1", "status: stopped")
	if !rt.isClosed(term.id) {
		t.Fatal("the adopted generation did not close the supervisor pane")
	}
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.stopped"}, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("stopped events = %+v, %v", events, err)
	}
	if refusals, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.refused"}, 10); err != nil || len(refusals) != 0 {
		t.Fatalf("refusals after adoption = %+v, %v", refusals, err)
	}
	if b, err := os.ReadFile(filepath.Join(h.vars["SECONDHAND_HOME"], "board.generation")); err != nil || strings.TrimSpace(string(b)) != live {
		t.Fatalf("board.generation after adoption = %q, %v", b, err)
	}
	startClaudeSupervisor(h)
	h.ok("supervisor", "stop")
	if refusals, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.refused"}, 10); err != nil || len(refusals) != 0 {
		t.Fatalf("refusals on the next invocation = %+v, %v", refusals, err)
	}
}

func TestADeadBareSavedGenerationIsNotAdopted(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	term := rt.terms[0]
	held := "2147483645 stale-marker"
	writeGeneration(t, h, "2147483646")
	h.vars["HAND_GENERATION"] = held
	out, errOut, code := h.run("supervisor", "stop")
	if code == 0 || !strings.Contains(errOut, "generation") {
		t.Fatalf("dead bare saved generation stop = %d %q %q", code, out, errOut)
	}
	if rt.isClosed(term.id) {
		t.Fatal("the dead bare saved generation closed the supervisor pane")
	}
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.refused"}, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("refusals = %+v, %v", events, err)
	}
	for _, want := range []string{"held generation " + held, "current 2147483646"} {
		if !strings.Contains(events[0].Detail, want) {
			t.Fatalf("refusal detail = %q, missing %q", events[0].Detail, want)
		}
	}
}

func TestALiveOtherGenerationRefusesToCloseTheSupervisorPane(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	term := rt.terms[0]
	held := liveGeneration(t, os.Getpid())
	current := liveGeneration(t, holdProcess(t))
	writeGeneration(t, h, held)
	h.vars["HAND_GENERATION"] = held
	writeGeneration(t, h, current)
	out, errOut, code := h.run("supervisor", "stop")
	if code == 0 || !strings.Contains(errOut, "generation") {
		t.Fatalf("live other generation stop = %d %q %q", code, out, errOut)
	}
	if rt.isClosed(term.id) {
		t.Fatal("the live other generation closed the supervisor pane")
	}
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.refused"}, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("refusals = %+v, %v", events, err)
	}
	for _, want := range []string{"held generation " + held, "current " + current, "hand supervisor stop"} {
		if !strings.Contains(events[0].Detail, want) {
			t.Fatalf("refusal detail = %q, missing %q", events[0].Detail, want)
		}
	}
	sup, ok, err := openStore(t, h).LatestSupervisor(context.Background())
	if err != nil || !ok || sup.Status != state.AttemptRunning {
		t.Fatalf("supervisor after the refusal = %+v, %v, %v", sup, ok, err)
	}
}

func TestAShortLivedStopStillClosesTheSupervisorPane(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	generation := liveGeneration(t, os.Getpid())
	writeGeneration(t, h, generation)
	h.vars["HAND_GENERATION"] = generation
	out := h.ok("supervisor", "stop")
	has(t, "stop", out, "supervisor: s1", "status: stopped")
	if !rt.isClosed(rt.terms[0].id) {
		t.Fatal("the typed stop did not close the supervisor pane")
	}
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.stopped"}, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("stopped events = %+v, %v", events, err)
	}
	for _, want := range []string{"requested by hand supervisor stop", "start " + strings.Fields(generation)[1], "luvus hand-"} {
		if !strings.Contains(events[0].Detail, want) {
			t.Fatalf("stop detail = %q, missing %q", events[0].Detail, want)
		}
	}
}

func TestADeadGenerationRefusesToCloseTheSupervisorPane(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	term := rt.terms[0]
	generation := "2147483646 stale-marker"
	writeGeneration(t, h, generation)
	h.vars["HAND_GENERATION"] = generation
	out, errOut, code := h.run("supervisor", "stop")
	if code == 0 || !strings.Contains(errOut, "generation") {
		t.Fatalf("dead generation stop = %d %q %q", code, out, errOut)
	}
	if rt.isClosed(term.id) {
		t.Fatal("the dead generation closed the supervisor pane")
	}
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.refused"}, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("refusals = %+v, %v", events, err)
	}
	for _, want := range []string{generation, "no longer alive", "hand supervisor stop"} {
		if !strings.Contains(events[0].Detail, want) {
			t.Fatalf("refusal detail = %q, missing %q", events[0].Detail, want)
		}
	}
}

func TestAStaleGenerationLeavesTheWatcherOfTheLiveBoardAlone(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	enableWatcher(t, h.home)
	root := h.vars["SECONDHAND_HOME"]
	live := liveGeneration(t, os.Getpid())
	dead := "2147483646 stale-marker"
	env := h.env(io.Discard, io.Discard)
	if started, err := cli.EnsureWatcher(context.Background(), env, h.home, root, live); err != nil || !started {
		t.Fatalf("first watcher = %v, %v", started, err)
	}
	waitLive(t, "the watcher of the live board", func() bool { return watchGeneration(h.home) == live })
	child, err := os.ReadFile(filepath.Join(h.home, "watch.child"))
	if err != nil {
		t.Fatal(err)
	}
	writeGeneration(t, h, live)
	if started, err := cli.EnsureWatcher(context.Background(), env, h.home, root, dead); err != nil || started {
		t.Fatalf("stale ensure = %v, %v", started, err)
	}
	if got := watchGeneration(h.home); got != live {
		t.Fatalf("watch.generation = %q, want %q", got, live)
	}
	if after, err := os.ReadFile(filepath.Join(h.home, "watch.child")); err != nil || !bytes.Equal(after, child) {
		t.Fatalf("the watcher restarted or died: %q, %v", after, err)
	}
}

func TestAStaleGenerationRestartsTheWatcherWithTheLiveBoard(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	enableWatcher(t, h.home)
	h.vars["HAND_TEST_REAL_WATCH"] = "1"
	t.Cleanup(func() { h.run("watch", "stop") })
	root := h.vars["SECONDHAND_HOME"]
	was := *cli.WatcherStartWait
	*cli.WatcherStartWait = time.Minute
	t.Cleanup(func() { *cli.WatcherStartWait = was })
	other := liveGeneration(t, holdProcess(t))
	live := liveGeneration(t, os.Getpid())
	dead := "2147483646 stale-marker"
	env := h.env(io.Discard, io.Discard)
	if started, err := cli.EnsureWatcher(context.Background(), env, h.home, root, other); err != nil || !started {
		t.Fatalf("first watcher = %v, %v", started, err)
	}
	var old []byte
	waitLive(t, "the watcher of the other board", func() bool {
		old, _ = os.ReadFile(filepath.Join(h.home, "watch.pid"))
		return bytes.HasSuffix(old, []byte("\n")) && watchGeneration(h.home) == other
	})
	writeGeneration(t, h, live)
	if started, err := cli.EnsureWatcher(context.Background(), env, h.home, root, dead); err != nil || !started {
		t.Fatalf("stale ensure = %v, %v", started, err)
	}
	waitLive(t, "the watcher of the live board", func() bool {
		pid, err := os.ReadFile(filepath.Join(h.home, "watch.pid"))
		return err == nil && !bytes.Equal(pid, old) && watchGeneration(h.home) == live
	})
	if got := watchGeneration(h.home); got == dead || got == other {
		t.Fatalf("watch.generation = %q", got)
	}
}

func TestAWatcherReseedsWhenTheBoardGenerationChanges(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	term := rt.terms[0]
	enableWatcher(t, h.home)
	h.vars["HAND_TEST_REAL_WATCH"] = "1"
	t.Cleanup(func() { h.run("watch", "stop") })
	root := h.vars["SECONDHAND_HOME"]
	was := *cli.WatcherStartWait
	*cli.WatcherStartWait = time.Minute
	t.Cleanup(func() { *cli.WatcherStartWait = was })
	first := liveGeneration(t, os.Getpid())
	second := liveGeneration(t, holdProcess(t))
	writeGeneration(t, h, first)
	env := h.env(io.Discard, io.Discard)
	if _, err := cli.EnsureWatcher(context.Background(), env, h.home, root, first); err != nil {
		t.Fatal(err)
	}
	var oldPID []byte
	waitLive(t, "the watcher of the first generation", func() bool {
		oldPID, _ = os.ReadFile(filepath.Join(h.home, "watch.pid"))
		return bytes.HasSuffix(oldPID, []byte("\n")) && watchGeneration(h.home) == first
	})
	writeGeneration(t, h, second)
	if _, err := cli.EnsureWatcher(context.Background(), env, h.home, root, second); err != nil {
		t.Fatal(err)
	}
	waitLive(t, "the watcher of the second generation", func() bool {
		pid, err := os.ReadFile(filepath.Join(h.home, "watch.pid"))
		return err == nil && !bytes.Equal(pid, oldPID) && watchGeneration(h.home) == second
	})
	if err := term.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	st := openStore(t, h)
	var events []state.Event
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		rt.srv.Publish("terminal.exited", map[string]any{"pane_id": term.pane, "terminal_id": term.id, "server_generation": rt.srv.Generation()})
		if events, _ = st.EventsAfter(context.Background(), 0, []string{"supervisor.exited"}, 10); len(events) == 1 {
			break
		}
	}
	if len(events) != 1 {
		log, _ := os.ReadFile(filepath.Join(h.home, "watch.log"))
		t.Fatalf("the reseeded watcher recorded no exit; watch.log:\n%s", log)
	}
}

func TestTheBoardRecordsTheGenerationItsWatchersHold(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	_, stop := startBoard(t, h, "127.0.0.1")
	root := h.vars["SECONDHAND_HOME"]
	generation, err := os.ReadFile(filepath.Join(root, "board.generation"))
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(generation))
	if len(fields) != 2 {
		t.Fatalf("board.generation = %q", generation)
	}
	pid, err := os.ReadFile(filepath.Join(root, "board.pid"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(pid), fields[0]+" ") {
		t.Fatalf("board.pid = %q, generation = %q", pid, generation)
	}
	stop()
	if _, err := os.Stat(filepath.Join(root, "board.generation")); !os.IsNotExist(err) {
		t.Fatalf("board.generation after stop: %v", err)
	}
}

func TestAWatcherExitNamesWhoRecordedIt(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	term := rt.terms[0]
	generation := liveGeneration(t, os.Getpid())
	writeGeneration(t, h, generation)
	h.vars["HAND_GENERATION"] = generation
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.runCtx(ctx, "watch", "--every", "50ms")
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	waitLive(t, "the watcher", func() bool {
		_, err := os.Stat(filepath.Join(h.home, "watch.pid"))
		return err == nil
	})
	if err := term.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	st := openStore(t, h)
	var events []state.Event
	var err error
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if events, err = st.EventsAfter(context.Background(), 0, []string{"supervisor.exited"}, 10); err == nil && len(events) == 1 {
			break
		}
	}
	if len(events) != 1 {
		t.Fatal("the watcher recorded no exit")
	}
	for _, want := range []string{"recorded by hand watch", "pid "} {
		if !strings.Contains(events[0].Detail, want) {
			t.Fatalf("exit detail = %q, missing %q", events[0].Detail, want)
		}
	}
}
