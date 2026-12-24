package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/boot"
	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/update"
)

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	eventuallyWithin(t, 30*time.Second, ok)
}

func eventuallyWithin(t *testing.T, d time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("condition not reached within %s", d)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func watchedEvents(t *testing.T, fx *attemptFixture) func(event string, n int) {
	t.Helper()
	fx.watchExited = make(chan struct{})
	handled := make(chan string, 4096)
	old := *cli.EventHandled
	*cli.EventHandled = func(event string) { handled <- event }
	t.Cleanup(func() { *cli.EventHandled = old })
	return func(event string, n int) {
		t.Helper()
		for n > 0 {
			select {
			case got := <-handled:
				if got == event {
					n--
				}
			case <-fx.watchExited:
				t.Fatalf("watch exited before %d %s events were handled: %s", n, event, fx.watchExit)
			case <-time.After(30 * time.Second):
				t.Fatalf("%d %s events not handled", n, event)
			}
		}
	}
}

func woken(fx *attemptFixture, kind string) bool {
	out, _, _ := fx.h.run("wait", "--after", "0", "--timeout", "1ms")
	return strings.Contains(out, ","+kind+",")
}

func publishBlocked(fx *attemptFixture, pane, agent string) {
	for range 2 {
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": pane, "status": "blocked", "agent": agent})
	}
}

func alertRows(t *testing.T, fx *attemptFixture) []state.Alert {
	t.Helper()
	rows, err := openStore(t, fx.h).Alerts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(rows)
	return rows
}

func wantAlert(t *testing.T, got state.Alert, kind, ref, text, link string, task int64) {
	t.Helper()
	if got.Kind != kind || got.Ref != ref || got.Text != text || got.Link != link || got.TaskID != task || !got.FetchedAt.IsZero() || !got.AckedAt.IsZero() {
		t.Fatalf("alert = %+v, want %s %s %q %q task %d unfetched", got, kind, ref, text, link, task)
	}
}

func fakeNotify(t *testing.T, fx *attemptFixture) string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, fx.h.vars["PATH"], notifierName(), "fake", map[string]string{"log": log})
	return log
}

func startWatch(t *testing.T, fx *attemptFixture, flags ...string) func() (string, int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		out, errOut string
		code        int
	}
	done := make(chan result, 1)
	go func() {
		out, errOut, code := fx.h.runCtx(ctx, append([]string{"watch"}, flags...)...)
		if fx.watchExited != nil {
			fx.watchExit = fmt.Sprintf("exit %d, out %q", code, out)
			close(fx.watchExited)
		}
		done <- result{out, errOut, code}
	}()
	stop := sync.OnceValues(func() (string, int) {
		cancel()
		r := <-done
		fx.watchStderr = r.errOut
		eventually(t, func() bool { return fx.rt.srv.Subscribers() == 0 })
		return r.out, r.code
	})
	t.Cleanup(func() { stop() })
	eventuallyWithin(t, 30*time.Second, func() bool { return fx.rt.srv.Subscribers() == 1 })
	return stop
}

func TestWatchReconnectsAfterARestartAndRecordsExits(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	fx.rt.srv.SetGeneration("gen-2")
	fx.rt.srv.DropSubscribers()
	eventually(t, func() bool { return woken(fx, "attempt.interrupted") })
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	fx.start()
	fx.rt.exitAll()
	fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": "3", "terminal_id": "term-2", "server_generation": "gen-2"})
	eventually(t, func() bool { return woken(fx, "attempt.exited") })
	if _, code := stop(); code != 0 {
		t.Fatalf("watch exit = %d", code)
	}
}

func TestExitedEventCarriesExitCode(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	fx.rt.exitAll()
	fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": "2", "terminal_id": "term-1", "server_generation": "gen-1", "detail": map[string]any{"exit_code": 3, "signal": nil}})
	eventually(t, func() bool { return woken(fx, "attempt.exited") })
	if _, code := stop(); code != 0 {
		t.Fatalf("watch exit = %d", code)
	}
	if out := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(out, "terminal exited (code 3)") {
		t.Fatalf("wake = %q", out)
	}
}

func TestSecondWatcherIsRefused(t *testing.T) {
	fx := newAttemptFixture(t)
	stop := startWatch(t, fx)
	defer stop()
	if _, errOut, code := fx.h.run("watch"); code != 3 || !strings.Contains(errOut, "another hand watch is running") {
		t.Fatalf("second watch code=%d stderr=%q", code, errOut)
	}
}

func TestStopWhileWatchingRecordsStopped(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.closeDelay = 300 * time.Millisecond })
	out, errOut, code := fx.h.run("attempt", "stop", "a1")
	if code != 0 || !strings.Contains(out, "status: stopped") {
		t.Fatalf("stop with a watcher: code=%d out=%q stderr=%q", code, out, errOut)
	}
}

func TestWatchReconcilesWithoutAnyEvent(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	fx.rt.exitAll()
	eventually(t, func() bool { return woken(fx, "attempt.exited") })
}

func TestOnlyWatchNeedsTheEventStream(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.rt.srv.Handle("uhp.capabilities", func(json.RawMessage) (any, error) {
		return map[string]any{"protocol": map[string]any{"name": "luvus-uhp", "major": 1}, "methods": luvus.Required, "server_generation": "gen-1"}, nil
	})
	fx.h.ok("attempt", "list")
	if _, errOut, code := fx.h.run("watch"); code == 0 || !strings.Contains(errOut, "lacks method events.subscribe") {
		t.Fatalf("watch without event stream: code=%d stderr=%q", code, errOut)
	}
}

func TestAutoresumeBringsTheSupervisorBack(t *testing.T) {
	for _, on := range []bool{true, false} {
		h, rt := newSupervisorFixture(t)
		policy := `{"supervisor":{"autoresume":` + strconv.FormatBool(on) + `}}`
		if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(policy), 0o644); err != nil {
			t.Fatal(err)
		}
		startClaudeSupervisor(h)
		session := rt.lastCreate().Command[3]
		rt.set(func(rt *fakeRuntime) { rt.status = "blocked" })
		h.ok("supervisor", "send", "--text", "queued before the restart")
		rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
		rt.srv.SetGeneration("gen-2")
		stop := startWatch(t, &attemptFixture{h: h, rt: rt}, "--every", "1h")
		if !on {
			st := openStore(t, h)
			eventually(t, func() bool {
				sup, _, err := st.LatestSupervisor(context.Background())
				return err == nil && sup.Status == "interrupted"
			})
			time.Sleep(200 * time.Millisecond)
			stop()
			if n := len(rt.srv.Calls("terminal.backend.create")); n != 1 {
				t.Fatalf("autoresume off made %d create calls", n)
			}
			continue
		}
		st := openStore(t, h)
		eventually(t, func() bool {
			sup, _, err := st.LatestSupervisor(context.Background())
			return err == nil && sup.ID == 2 && sup.Status == "running"
		})
		eventually(t, func() bool { return slices.Contains(rt.prompts(), "queued before the restart") })
		out, _ := stop()
		if argv := rt.lastCreate().Command; !slices.Equal(argv[1:], []string{"--dangerously-skip-permissions", "--resume", session, "--model", "sonnet", "--effort", "low"}) {
			t.Fatalf("argv = %q", argv)
		}
		if !strings.Contains(out, "supervisor s2 resumed") {
			t.Fatalf("watch out = %q", out)
		}
	}
}

func wantPID(t *testing.T, path string) {
	t.Helper()
	var lines []string
	eventually(t, func() bool {
		b, err := os.ReadFile(path)
		lines = strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		return err == nil && len(strings.SplitN(lines[0], " ", 3)) == 3
	})
	f := strings.SplitN(lines[0], " ", 3)
	m, err := luvus.ProcStartMarker(os.Getpid())
	exe, xerr := os.Executable()
	if xerr == nil {
		exe, xerr = update.Target(exe)
	}
	if err != nil || xerr != nil || f[0] != strconv.Itoa(os.Getpid()) || f[1] != m || f[2] != exe {
		t.Fatalf("%s = %q, want %d %s %s (%v, %v)", path, lines, os.Getpid(), m, exe, err, xerr)
	}
	if id := boot.Stable(); id != "" && (len(lines) != 2 || !strings.HasPrefix(lines[1], "boot "+id+" ")) {
		t.Fatalf("%s = %q, want a second line naming boot %s", path, lines, id)
	} else if id == "" && len(lines) != 1 {
		t.Fatalf("%s = %q, want one line", path, lines)
	}
}

func TestPidFileWrittenAndRemoved(t *testing.T) {
	fx := newAttemptFixture(t)
	stop := startWatch(t, fx)
	wantPID(t, filepath.Join(fx.h.home, "watch.pid"))
	stop()
	if _, err := os.Stat(filepath.Join(fx.h.home, "watch.pid")); !os.IsNotExist(err) {
		t.Fatalf("watch.pid after exit: %v", err)
	}
	_, stopBoard := startBoard(t, fx.h, "127.0.0.1")
	wantPID(t, filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.pid"))
	stopBoard()
	if _, err := os.Stat(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.pid")); !os.IsNotExist(err) {
		t.Fatalf("board.pid after exit: %v", err)
	}
}

func TestWatchRunsWhenItsPidFileIsUnwritable(t *testing.T) {
	fx := newAttemptFixture(t)
	pid := filepath.Join(fx.h.home, "watch.pid")
	if err := os.Mkdir(pid, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		errOut string
		code   int
	}
	done := make(chan result, 1)
	go func() {
		_, errOut, code := fx.h.runCtx(ctx, "watch")
		done <- result{errOut, code}
	}()
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	if _, errOut, code := fx.h.runCtx(context.Background(), "watch"); code != 3 || !strings.Contains(errOut, "another hand watch is running") {
		t.Fatalf("second watch = %d %q; want the lock held", code, errOut)
	}
	cancel()
	r := <-done
	if r.code != 0 || !strings.Contains(r.errOut, "warning: cannot write "+pid+": ") || !strings.Contains(r.errOut, "; hand update will not stop this process\n") {
		t.Fatalf("watch = %d %q", r.code, r.errOut)
	}
}

func TestBoardRunsWhenItsPidFileIsUnwritable(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	pid := filepath.Join(h.vars["SECONDHAND_HOME"], "board.pid")
	if err := os.Mkdir(pid, 0o700); err != nil {
		t.Fatal(err)
	}
	_, stop := startBoard(t, h, "127.0.0.1")
	if out := stop(); !strings.Contains(out, "warning: cannot write "+pid+": ") {
		t.Fatalf("board output = %q", out)
	}
}

func turnEvents(t *testing.T, fx *attemptFixture) []state.Event {
	t.Helper()
	events, err := openStore(t, fx.h).EventsAfter(context.Background(), 0, []string{"attempt.quiet", "attempt.idle"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestAStopThatRacesATurnEndLeavesTheWatcherRunning(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	st := openStore(t, fx.h)
	stop := startWatch(t, fx)
	defer stop()
	var ended atomic.Bool
	fx.rt.set(func(rt *fakeRuntime) {
		rt.onRead = func() {
			if _, err := st.EndAttempt(context.Background(), 1, state.AttemptStopped, "stopped by operator"); err != nil {
				t.Error(err)
			}
			ended.Store(true)
		}
	})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, ended.Load)
	fx.rt.set(func(*fakeRuntime) {})
	time.Sleep(300 * time.Millisecond)
	if fx.rt.srv.Subscribers() != 1 {
		t.Fatal("the watcher dropped its event stream after a stop raced a turn end")
	}
	out, _ := stop()
	if strings.Contains(out, "luvus:") || len(turnEvents(t, fx)) != 0 {
		t.Fatalf("output = %q, turn events = %+v", out, turnEvents(t, fx))
	}
}

func TestWatchStartSurvivesAProbe(t *testing.T) {
	fx := newAttemptFixture(t)
	probe, err := os.OpenFile(filepath.Join(fx.h.home, "watch.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := flock.Lock(probe, false); !ok || err != nil {
		t.Fatalf("probe lock = %v, %v", ok, err)
	}
	time.AfterFunc(20*time.Millisecond, func() { _ = probe.Close() })
	stop := startWatch(t, fx)
	if out, code := stop(); code != 0 {
		t.Fatalf("watch exit = %d, out %q", code, out)
	}
}

func TestWatchReconcilesOnATerminalExitOrPaneClose(t *testing.T) {
	for event, data := range map[string]map[string]any{
		"terminal.exited": {"pane_id": "2", "terminal_id": "term-1", "server_generation": "gen-1"},
		"pane.closed":     {"pane_id": "2"},
	} {
		t.Run(event, func(t *testing.T) {
			fx := newAttemptFixture(t)
			fx.start()
			stop := startWatch(t, fx)
			t.Cleanup(func() { stop() })
			eventually(t, func() bool { return explains(fx.rt) > 0 })
			fx.rt.exitAll()
			fx.rt.srv.Publish(event, data)
			eventually(t, func() bool { return woken(fx, "attempt.exited") })
			if n := len(fx.rt.srv.Calls("events.subscribe")); n != 1 {
				t.Fatalf("subscribed %d times, want 1", n)
			}
		})
	}
}

func TestWatchReconnectsOnResyncRequired(t *testing.T) {
	fx := newAttemptFixture(t)
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.srv.Publish("events.resync_required", map[string]any{})
	eventually(t, func() bool { return len(fx.rt.srv.Calls("events.subscribe")) == 2 })
}

const claudeLimit = "● Fixing login\n  ⎿  You've hit your session limit · resets 6:10am (Asia/Jakarta)\n\n> "

func longEvents(t *testing.T, fx *attemptFixture) []state.Event {
	t.Helper()
	events, err := openStore(t, fx.h).EventsAfter(context.Background(), 0, []string{"attempt.long"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestAttemptShowKeepsTheLastScreenOfAnAttemptThatExited(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen = "\x1b[31mfixture failure\x1b[0m\x07 in step 3\r\n" + strings.Repeat("filler line\n", 400) + "last fixture line\x00"
	})
	stop := startWatch(t, fx)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	fx.rt.exitAll()
	fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": "2", "terminal_id": "term-1", "server_generation": "gen-1"})
	eventually(t, func() bool { return woken(fx, "attempt.exited") })
	if _, code := stop(); code != 0 {
		t.Fatalf("watch exit = %d", code)
	}
	show := fx.h.ok("attempt", "show", "a1")
	_, block, _ := strings.Cut(show, "last_screen: |\n")
	line := block
	if !strings.HasSuffix(strings.TrimRight(line, "\n"), "  last fixture line") || strings.Contains(line, "fixture failure") || strings.Contains(line, `\n`) || strings.ContainsAny(show, "\x1b\x00\x07") || len(line) > 2400 {
		t.Fatalf("attempt show = %q", show)
	}
	for _, cmd := range [][]string{{"wait", "--after", "0", "--timeout", "1ms"}, {"orient"}, {"events"}} {
		if out, _, _ := fx.h.run(cmd...); strings.Contains(out, "last fixture line") {
			t.Fatalf("hand %s leaks the screen: %q", cmd[0], out)
		}
	}
}

func TestAttemptShowHasNoScreenWhenNoReadSucceeded(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.readFail = "fixture screen", "internal" })
	stop := startWatch(t, fx)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return len(fx.rt.srv.Calls("agent.read")) >= 1 })
	fx.rt.exitAll()
	fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": "2", "terminal_id": "term-1", "server_generation": "gen-1"})
	eventually(t, func() bool { return woken(fx, "attempt.exited") })
	if _, code := stop(); code != 0 {
		t.Fatalf("watch exit = %d", code)
	}
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: exited") || strings.Contains(show, "last_screen") {
		t.Fatalf("attempt show = %q", show)
	}
}

func TestWatchChecksTheHomeOnlyForEventsItActsOn(t *testing.T) {
	fx := newAttemptFixture(t)
	waitHandled := watchedEvents(t, fx)
	fx.start()
	stop := startWatch(t, fx, "--every", "1h")
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	publishBlocked(fx, "2", "claude")
	waitHandled("pane.agent_status_changed", 2)
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	if err := os.WriteFile(fleetLink(t, fx.h), []byte(t.TempDir()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 50 {
		fx.rt.srv.Publish("terminal.output_ready", map[string]any{"terminal_id": "t2"})
	}
	waitHandled("terminal.output_ready", 50)
	if n := fx.rt.srv.Subscribers(); n != 1 {
		t.Fatalf("subscribers after unrelated events = %d, want 1", n)
	}
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "9", "status": "working", "agent": "claude"})
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 0 })
	out, code := stop()
	if code != 3 {
		t.Fatalf("watch exit = %d, want 3, out %q", code, out)
	}
}
