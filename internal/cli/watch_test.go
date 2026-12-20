package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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
		out  string
		code int
	}
	done := make(chan result, 1)
	go func() {
		out, _, code := fx.h.runCtx(ctx, append([]string{"watch"}, flags...)...)
		if fx.watchExited != nil {
			fx.watchExit = fmt.Sprintf("exit %d, out %q", code, out)
			close(fx.watchExited)
		}
		done <- result{out, code}
	}()
	stop := sync.OnceValues(func() (string, int) {
		cancel()
		r := <-done
		eventually(t, func() bool { return fx.rt.srv.Subscribers() == 0 })
		return r.out, r.code
	})
	t.Cleanup(func() { stop() })
	eventuallyWithin(t, 30*time.Second, func() bool { return fx.rt.srv.Subscribers() == 1 })
	return stop
}

func TestWatchRecordsBlockedAndQuietTurnsOnce(t *testing.T) {
	fx := newAttemptFixture(t)
	notes := fakeNotify(t, fx)
	fx.start()
	stop := startWatch(t, fx)
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	blocked := map[string]any{"pane": "2", "status": "blocked", "agent": "claude"}
	fx.rt.srv.Publish("pane.agent_status_changed", blocked)
	fx.rt.srv.Publish("pane.agent_status_changed", blocked)
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "9", "status": "blocked", "agent": "claude"})
	out, code := stop()
	if code != 0 {
		t.Fatalf("watch exit = %d, out %q", code, out)
	}
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.blocked,"); n != 1 {
		t.Fatalf("attempt.blocked recorded %d times, want 1", n)
	}
	if !strings.Contains(out, `observed: "a1 blocked: Do you want to proceed?"`) {
		t.Fatalf("watch out = %q", out)
	}
	if runtime.GOOS == "windows" {
		t.Skip("desktop notifications are Unix-only")
	}
	name := filepath.Base(fx.h.home)
	for _, want := range []string{" " + name + " a1 blocked: Do you want to proceed?", " " + name + " a1 quiet: turn ended"} {
		eventually(t, func() bool {
			log, _ := os.ReadFile(notes)
			return strings.Contains(string(log), want)
		})
	}
}

func TestWatchIgnoresABlockThatLastsOnePoll(t *testing.T) {
	fx := newAttemptFixture(t)
	notes := fakeNotify(t, fx)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen = "I will:\n1. Read the watcher\n2. Change observe\n3. Run the tests"
		rt.status, rt.hint = "blocked", "its screen waits for a key"
	})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "blocked", "agent": "claude"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "working", "" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	if woken(fx, "attempt.blocked") {
		t.Fatal("a block that lasted one poll woke the supervisor")
	}
	if out := fx.h.ok("orient"); strings.Contains(out, "blocked") || !strings.Contains(out, "a1 running") {
		t.Fatalf("orient = %q", out)
	}
	stop()
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.blocked,"); n != 0 {
		t.Fatalf("attempt.blocked recorded %d times, want 0", n)
	}
	if b, _ := os.ReadFile(notes); strings.Contains(string(b), "a1 blocked:") {
		t.Fatalf("a one-poll block notified: %q", b)
	}
}

func TestWatchIgnoresThreeOnePollFlickers(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	n := fx.rt.explained()
	stop := startWatch(t, fx)
	defer stop()
	eventually(t, func() bool { return fx.rt.explained() > n })
	for range 3 {
		fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "blocked", "agent": "claude"})
		fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "working", "" })
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "done" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	stop()
	events := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	if n := strings.Count(events, ",attempt.blocked,"); n != 0 {
		t.Fatalf("three one-poll flickers recorded attempt.blocked %d times", n)
	}
	if n := strings.Count(events, ",attempt.working,"); n != 0 {
		t.Fatalf("three one-poll flickers recorded attempt.working %d times", n)
	}
}

func TestWatchNotesAPersistentBlockOnce(t *testing.T) {
	fx := newAttemptFixture(t)
	notes := fakeNotify(t, fx)
	fx.start()
	stop := startWatch(t, fx, "--every", "50ms")
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "blocked", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "blocked", "agent": "claude"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "working", "" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	stop()
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.blocked,"); n != 1 {
		t.Fatalf("attempt.blocked recorded %d times, want 1", n)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if b, _ := os.ReadFile(notes); strings.Count(string(b), "a1 blocked:") != 1 {
		t.Fatalf("a persistent block notified more than once: %q", b)
	}
}

func TestWatchNotesABlockAgainAfterTheWorkerWorks(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	blocked := map[string]any{"pane": "2", "status": "blocked", "agent": "claude"}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	fx.rt.srv.Publish("pane.agent_status_changed", blocked)
	fx.rt.srv.Publish("pane.agent_status_changed", blocked)
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "working", "" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	eventually(t, func() bool { return !strings.Contains(fx.h.ok("orient"), "running blocked") })
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	fx.rt.srv.Publish("pane.agent_status_changed", blocked)
	fx.rt.srv.Publish("pane.agent_status_changed", blocked)
	eventually(t, func() bool {
		return strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.blocked,") == 2
	})
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "working", "" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.blocked,"); n != 2 {
		t.Fatalf("attempt.blocked recorded %d times, want 2", n)
	}
}

func TestWatchRunsTheNotifyCommandForADecision(t *testing.T) {
	fx := newAttemptFixture(t)
	desktop := fakeNotify(t, fx)
	log := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, fx.h.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": log})
	policy := `{"notify":["hand-notify","--title","a b; $(x)"]}`
	if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.addr"), []byte("127.0.0.1:7777\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stop := startWatch(t, fx, "--every", "50ms")
	defer stop()
	fx.h.ok("decision", "ask", "t1", "Keep the old cookie name?\nIt breaks old sessions.")
	var got string
	eventually(t, func() bool {
		b, _ := os.ReadFile(log)
		got = string(b)
		return got != ""
	})
	fields := strings.Split(strings.TrimSpace(got), "|")
	if len(fields) != 7 || strings.Join(fields[:5], "|") != "--title|a b; $(x)|decision.asked|d1|t1 decision: Keep the old cookie name?" {
		t.Fatalf("notify call = %q", got)
	}
	if fields[5] != "" {
		t.Fatalf("board url = %q, want empty with a board running", fields[5])
	}
	if !regexp.MustCompile(`^handboard://open/f[0-9a-f]{12}/decision/d1$`).MatchString(fields[6]) {
		t.Fatalf("app url = %q", fields[6])
	}
	time.Sleep(200 * time.Millisecond)
	if b, _ := os.ReadFile(log); strings.Count(string(b), "\n") != 1 {
		t.Fatalf("notify ran more than once: %q", b)
	}
	rows := alertRows(t, fx)
	if len(rows) != 1 {
		t.Fatalf("alerts = %+v", rows)
	}
	wantAlert(t, rows[0], "decision.asked", "d1", "t1 decision: Keep the old cookie name?", "handboard://open/"+fleetID(t, fx.h)+"/decision/d1", 1)
	if b, _ := os.ReadFile(desktop); len(b) != 0 {
		t.Fatalf("desktop notifier ran: %q", b)
	}
}

func TestWatchAlertsPromptlyWhenADecisionIsAsked(t *testing.T) {
	fx := newAttemptFixture(t)
	st := openStore(t, fx.h)
	waitHandled := watchedEvents(t, fx)
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.srv.Publish("terminal.output_ready", map[string]any{"terminal_id": "t2"})
	waitHandled("terminal.output_ready", 1)
	start := time.Now()
	fx.h.ok("decision", "ask", "t1", "Keep the old cookie name?")
	eventuallyWithin(t, time.Second, func() bool {
		rows, err := st.Alerts(context.Background())
		return err == nil && len(rows) == 1
	})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("decision alert arrived after %s, want within 1s", elapsed)
	}
	rows, err := st.Alerts(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatalf("alerts = %+v, %v", rows, err)
	}
	wantAlert(t, rows[0], "decision.asked", "d1", "t1 decision: Keep the old cookie name?", "handboard://open/"+fleetID(t, fx.h)+"/decision/d1", 1)
}

func TestWatchDrainsMoreThanAWakeBatchOfDecisions(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	waitHandled := watchedEvents(t, fx)
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.srv.Publish("terminal.output_ready", map[string]any{"terminal_id": "t2"})
	waitHandled("terminal.output_ready", 1)
	gate := make(chan struct{})
	entered := make(chan struct{})
	var once, release sync.Once
	defer release.Do(func() { close(gate) })
	fx.rt.set(func(rt *fakeRuntime) {
		rt.status, rt.hint = "blocked", "Do you want to proceed?"
		rt.onRead = func() {
			once.Do(func() { close(entered) })
			<-gate
		}
	})
	blocked := map[string]any{"pane": "2", "status": "blocked", "agent": "claude"}
	fx.rt.srv.Publish("pane.agent_status_changed", blocked)
	fx.rt.srv.Publish("pane.agent_status_changed", blocked)
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("watcher did not read the blocked screen")
	}
	const asks = 51
	for i := range asks {
		fx.h.ok("decision", "ask", "t1", fmt.Sprintf("Question %d?", i+1))
	}
	release.Do(func() { close(gate) })
	st := openStore(t, fx.h)
	eventuallyWithin(t, 5*time.Second, func() bool {
		rows, err := st.Alerts(context.Background())
		if err != nil {
			return false
		}
		n := 0
		for _, row := range rows {
			if row.Kind == "decision.asked" {
				n++
			}
		}
		return n == asks
	})
}

func TestWatchWakesPromptlyOnAnAnsweredDecision(t *testing.T) {
	fx := newAttemptFixture(t)
	startClaudeSupervisor(fx.h)
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "idle", "" })
	waitHandled := watchedEvents(t, fx)
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.srv.Publish("terminal.output_ready", map[string]any{"terminal_id": "t2"})
	waitHandled("terminal.output_ready", 1)
	fx.h.ok("decision", "ask", "t1", "Keep it?")
	start := time.Now()
	fx.h.ok("decision", "answer", "d1", "yes")
	eventuallyWithin(t, time.Second, func() bool { return len(fx.rt.prompts()) == 1 })
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("decision wake arrived after %s, want within 1s", elapsed)
	}
	wake := fx.rt.prompts()[0]
	if !strings.HasPrefix(wake, "[hand v1 wake]\n") || !strings.Contains(wake, "\ndecision.answered d1 (t1 \"Fix login\")") {
		t.Fatalf("wake = %q", wake)
	}
}

func TestWatchReconcilesOtherChangesAfterAPromptDecision(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	waitHandled := watchedEvents(t, fx)
	stop := startWatch(t, fx, "--every", "50ms")
	defer stop()
	fx.rt.srv.Publish("terminal.output_ready", map[string]any{"terminal_id": "t2"})
	waitHandled("terminal.output_ready", 1)
	fx.h.ok("decision", "ask", "t1", "Keep the old cookie name?")
	eventually(t, func() bool { return len(alertRows(t, fx)) == 1 })
	fx.h.ok("wake", "--after", "30m", "--note", "check PR 909")
	fx.h.advance(30 * time.Minute)
	wantTimerWake(t, fx, 1, "timer.fired w1: check PR 909")
}

func TestWatchLinksAnAttemptAlertAndNamesAMissingNotifyCommand(t *testing.T) {
	fx := newAttemptFixture(t)
	log := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, fx.h.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": log})
	write := func(argv string) {
		policy := `{"notify":` + argv + `}`
		if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(policy), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`["hand-notify"]`)
	if err := os.WriteFile(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.addr"), []byte("127.0.0.1:7777\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.start()
	stop := startWatch(t, fx)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool {
		b, _ := os.ReadFile(log)
		return strings.Contains(string(b), "attempt.quiet|a1|")
	})
	b, _ := os.ReadFile(log)
	if !regexp.MustCompile(`\|\|handboard://open/f[0-9a-f]{12}/attempt/a1$`).MatchString(strings.TrimSpace(string(b))) {
		t.Fatalf("notify call = %q", b)
	}
	write(`["no-such-notifier"]`)
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return len(alertRows(t, fx)) == 2 })
	out, _ := stop()
	if !strings.Contains(out, "notify: ") {
		t.Fatalf("watch out = %q", out)
	}
	rows := alertRows(t, fx)
	if len(rows) != 2 || rows[0].Kind != "attempt.quiet" || rows[1].Kind != "attempt.blocked" || rows[1].Ref != "a1" || !strings.Contains(rows[1].Text, "Do you want to proceed?") {
		t.Fatalf("a missing notify command stopped the feed: %+v", rows)
	}
}

func TestWatchRecordsNoAlertWithNotifyOff(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--notify=false")
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	time.Sleep(200 * time.Millisecond)
	if rows := alertRows(t, fx); len(rows) != 0 {
		t.Fatalf("alerts = %+v", rows)
	}
}

func TestWatchDoesNotAlertForAnIdleTurn(t *testing.T) {
	fx := newAttemptFixture(t)
	log := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, fx.h.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": log})
	policy := `{"notify":["hand-notify"]}`
	if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	eventually(t, func() bool {
		b, _ := os.ReadFile(log)
		return strings.Contains(string(b), "attempt.quiet|a1|")
	})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 2 })
	if events := turnEvents(t, fx); events[1].Kind != "attempt.idle" {
		t.Fatalf("second turn = %+v", events)
	}
	time.Sleep(200 * time.Millisecond)
	if b, _ := os.ReadFile(log); strings.Count(string(b), "\n") != 1 || strings.Contains(string(b), "attempt.idle") {
		t.Fatalf("an idle turn notified: %q", b)
	}
	rows := alertRows(t, fx)
	if len(rows) != 1 {
		t.Fatalf("alerts = %+v", rows)
	}
	wantAlert(t, rows[0], "attempt.quiet", "a1", "a1 quiet: turn ended without a new report", "handboard://open/"+fleetID(t, fx.h)+"/attempt/a1", 1)
}

func TestWatchSaysOnceThatAnUnreadablePolicyFallsBackToTheDesktopNotifier(t *testing.T) {
	fx := newAttemptFixture(t)
	if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(`{"notify":`), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.start()
	stop := startWatch(t, fx)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	out, _ := stop()
	if n := strings.Count(out, "routing.json unreadable, using the desktop notifier: "); n != 1 {
		t.Fatalf("warned %d times, want 1; out %q", n, out)
	}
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

func TestWatchRecordsAQuietTurnAgainAfterAReconnect(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	done := map[string]any{"pane": "2", "status": "done", "agent": "claude"}
	fx.rt.srv.Publish("pane.agent_status_changed", done)
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	fx.rt.srv.DropSubscribers()
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	fx.rt.srv.Publish("pane.agent_status_changed", done)
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 2 })
}

func TestWatchRecordsAQuietTurnWhenADeclinedPromptLeavesTheWorkerIdle(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Esc to cancel · Tab to amend" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestWatchIgnoresAnIdlePaneBeforeTheWorkerWorks(t *testing.T) {
	fx := newAttemptFixture(t)
	stop := startWatch(t, fx)
	defer stop()
	fx.start()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "claude"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Enter to confirm" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	if woken(fx, "attempt.quiet") {
		t.Fatal("an idle pane the watcher never saw working was recorded as a quiet turn")
	}
}

func TestOrientStopsShowingBlockedOnceTheWorkerWorksAgain(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return strings.Contains(fx.h.ok("orient"), "a1 running blocked: Do you want to proceed?") })
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	eventually(t, func() bool { return !strings.Contains(fx.h.ok("orient"), "running blocked") })
	if out := fx.h.ok("orient"); !strings.Contains(out, "a1 running,") {
		t.Fatalf("orient = %q", out)
	}
}

func TestOrientStopsShowingABlockNotedAtLaunchOnceTheWatcherSeesWork(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = opencodeWorking80x24, "working" })
	fx.h.ok("attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1")
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	time.Sleep(500 * time.Millisecond)
	if err := openStore(t, fx.h).NoteAttempt(context.Background(), 1, "blocked", "briefing not submitted; press Enter"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return !strings.Contains(fx.h.ok("orient"), "running blocked") })
	if out := fx.h.ok("orient"); !strings.Contains(out, "a1 running,") {
		t.Fatalf("orient = %q", out)
	}
}

func TestACopilotLaunchNoteStaysUntilTheTurnEnds(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.startCopilot()
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	time.Sleep(500 * time.Millisecond)
	note := `copilot does not have model "x" and runs on auto instead; check the screen`
	if err := openStore(t, fx.h).NoteAttempt(context.Background(), 1, "blocked", note); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if out := fx.h.ok("orient"); !strings.Contains(out, "a1 running blocked: ") {
		t.Fatalf("orient = %q", out)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "copilot"})
	eventually(t, func() bool { return !strings.Contains(fx.h.ok("orient"), "running blocked") })
}

func TestWatchCatchesUpOnATurnThatEndedAfterABlockWasCleared(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Esc to cancel · Tab to amend" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	eventually(t, func() bool { return !strings.Contains(fx.h.ok("orient"), "running blocked") })
	stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	stop = startWatch(t, fx)
	defer stop()
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestWatchCatchesUpOnATurnThatEndedWhileItWasDown(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Esc to cancel · Tab to amend" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	stop = startWatch(t, fx)
	defer stop()
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestWatchCatchesUpOnAScreenThatBlockedWhileItWasDown(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Esc to cancel · Tab to amend" })
	stop := startWatch(t, fx, "--every", "100ms")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	stop()
	waitHandled := watchedEvents(t, fx)
	stop = startWatch(t, fx, "--every", "100ms")
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "blocked", "agent": "claude"})
	waitHandled("pane.agent_status_changed", 1)
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "done" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.blocked,"); n != 1 {
		t.Fatalf("attempt.blocked recorded %d times across a restart, want 1", n)
	}
}

func TestWatchCatchesUpOnATurnASentMessageStarted(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	if err := openStore(t, fx.h).NoteAttempt(context.Background(), 1, "sent", "12 bytes"); err != nil {
		t.Fatal(err)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	stop := startWatch(t, fx)
	defer stop()
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestWatchCatchesUpOnAScreenThatBlockedAfterAQuietTurn(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Esc to cancel · Tab to amend" })
	stop = startWatch(t, fx, "--every", "100ms")
	defer stop()
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
}

func TestWatchLeavesAFreshIdleWorkerAloneAfterARestart(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Enter to confirm" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	if woken(fx, "attempt.quiet") {
		t.Fatal("a worker idle since its launch was recorded as a quiet turn after a restart")
	}
}

func TestWatchRecordsNoQuietUntilTheAttemptHasWorked(t *testing.T) {
	old := *cli.QuietGrace
	*cli.QuietGrace = time.Minute
	t.Cleanup(func() { *cli.QuietGrace = old })

	fresh := newAttemptFixture(t)
	fresh.start()
	stop := startWatch(t, fresh)
	defer stop()
	working := map[string]any{"pane": "2", "status": "working", "agent": "claude"}
	idle := map[string]any{"pane": "2", "status": "idle", "agent": "claude"}
	fresh.rt.srv.Publish("pane.agent_status_changed", working)
	fresh.rt.srv.Publish("pane.agent_status_changed", idle)
	fresh.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Enter to confirm" })
	publishBlocked(fresh, "2", "claude")
	eventually(t, func() bool { return woken(fresh, "attempt.blocked") })
	if woken(fresh, "attempt.quiet") {
		t.Fatal("a fresh attempt that only read idle while it started was recorded as a quiet turn")
	}
	stop()

	worked := newAttemptFixture(t)
	worked.start()
	worked.h.advance(2 * time.Minute)
	stop = startWatch(t, worked)
	defer stop()
	worked.rt.srv.Publish("pane.agent_status_changed", idle)
	eventually(t, func() bool { return woken(worked, "attempt.quiet") })
	if n := strings.Count(worked.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.quiet,"); n != 1 {
		t.Fatalf("attempt.quiet recorded %d times, want 1", n)
	}
}

func TestWatchRecordsAQuietTurnWhenTheClockMovedBack(t *testing.T) {
	old := *cli.QuietGrace
	*cli.QuietGrace = time.Hour
	t.Cleanup(func() { *cli.QuietGrace = old })

	fx := newAttemptFixture(t)
	fx.start()
	fx.h.advance(-time.Minute)
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestWatchReconcilesWithoutAnyEvent(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	fx.rt.exitAll()
	eventually(t, func() bool { return woken(fx, "attempt.exited") })
}

func TestWatchIsNotBlockedByASlowNotifier(t *testing.T) {
	fx := newAttemptFixture(t)
	fakebin.Install(t, fx.h.vars["PATH"], notifierName(), "fake", map[string]string{"sleep": "5s"})
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	publishBlocked(fx, "2", "claude")
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	start := time.Now()
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	if time.Since(start) > 3*time.Second {
		t.Fatalf("quiet recorded after %s behind a slow notifier", time.Since(start))
	}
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

func TestWatchDeliversPendingNotificationsBeforeExiting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("desktop notifications are Unix-only")
	}
	fx := newAttemptFixture(t)
	log := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, fx.h.vars["PATH"], notifierName(), "fake", map[string]string{"sleep": "500ms", "log": log})
	fx.start()
	stop := startWatch(t, fx)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	stop()
	got, _ := os.ReadFile(log)
	if !strings.Contains(string(got), "a1 quiet: turn ended") {
		t.Fatalf("notification lost at shutdown: %q", got)
	}
}

func TestQuietTurnSaysWhetherTheWorkerReported(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	done := map[string]any{"pane": "2", "status": "done", "agent": "claude"}
	working := map[string]any{"pane": "2", "status": "working", "agent": "claude"}
	fx.rt.srv.Publish("pane.agent_status_changed", done)
	eventually(t, func() bool {
		return strings.Contains(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), `"a1: turn ended without a new report"`)
	})
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", "Fixed login")
	fx.rt.srv.Publish("pane.agent_status_changed", working)
	fx.rt.srv.Publish("pane.agent_status_changed", done)
	eventually(t, func() bool {
		return slices.ContainsFunc(turnEvents(t, fx), func(e state.Event) bool { return e.Detail == "a1: turn ended; reported r1 done" })
	})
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

func TestRepeatedQuietWakesOnce(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	for range 3 {
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "claude"})
	}
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 3 })
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.quiet,"); n != 1 {
		t.Fatalf("three quiet turns woke the supervisor %d times, want 1: %+v", n, turnEvents(t, fx))
	}
}

func TestQuietRightAfterReportDoesNotWake(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", "Fixed login")
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "claude"})
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	if woken(fx, "attempt.quiet") {
		t.Fatalf("a turn that ended right after its report woke the supervisor twice: %+v", turnEvents(t, fx))
	}
}

func TestQuietAfterDoneDoesNotWake(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", "Fixed login")
	fx.h.now = fx.h.now.Add(time.Hour)
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "claude"})
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	out := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	if strings.Contains(out, ",attempt.quiet,") || !strings.Contains(out, `,attempt.reported,t1,"a1: r1 done"`) {
		t.Fatalf("a turn that ended an hour after a done report reached the supervisor: %q", out)
	}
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

func TestQuietAfterProgressWakes(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "progress", "--text", "Halfway")
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "claude"})
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	if !woken(fx, "attempt.quiet") {
		t.Fatalf("a turn that ended right after a progress report did not wake: %+v", turnEvents(t, fx))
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

func TestWatchRecordsALimitedTurnInsteadOfQuiet(t *testing.T) {
	fx := newAttemptFixture(t)
	notes := fakeNotify(t, fx)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	got := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	if !strings.Contains(got, `,attempt.limited,t1,"a1: You've hit your session limit · resets 6:10am (Asia/Jakarta) (~2026-09-26T23:10:00Z)"`) || strings.Contains(got, ",attempt.quiet,") {
		t.Fatalf("wait = %q", got)
	}
	if runtime.GOOS == "windows" {
		t.Skip("desktop notifications are Unix-only")
	}
	eventually(t, func() bool {
		log, _ := os.ReadFile(notes)
		return strings.Contains(string(log), "a1 limited: You've hit your session limit")
	})
}

func TestWatchCatchesUpOnALimitedTurnOnce(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
	stop := startWatch(t, fx)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	stop()
	fx.rt.set(func(rt *fakeRuntime) {
		rt.status, rt.screen = "done", claudeLimit+"\nDo you want to proceed?\n❯ 1. Yes"
	})
	stop = startWatch(t, fx)
	defer stop()
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	got := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	if n := strings.Count(got, ",attempt.limited,"); n != 1 || strings.Contains(got, ",attempt.quiet,") {
		t.Fatalf("attempt.limited recorded %d times across a restart: %q", n, got)
	}
}

func TestWatchRecordsAQuietTurnWhileAnEarlierLimitLineStaysOnScreen(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	screen := strings.TrimSuffix(claudeLimit, "> ")
	for i, line := range []string{"● Fixed login", "● Checked the tests", "  ⎿  You've hit your weekly limit · resets Sep 27, 5pm (Asia/Jakarta)"} {
		screen += line + "\n\n"
		fx.rt.set(func(rt *fakeRuntime) { rt.screen = screen + "> " })
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
		eventually(t, func() bool {
			return len(turnEvents(t, fx))+strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.limited,") == i+2
		})
	}
	got := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	if n := strings.Count(got, ",attempt.limited,"); n != 2 || !strings.Contains(got, "a1: You've hit your weekly limit") || len(turnEvents(t, fx)) != 2 {
		t.Fatalf("an earlier limit line was recorded again, or a new one was missed: %q", got)
	}
}

func TestWatchRecordsAnAgyLimitOnceWhileItStaysOnScreen(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.startAgy()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen = "⚠ Individual quota reached. Please upgrade your subscription to increase your\n  limits. Resets in 118h19m26s.\n\n> "
	})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "agy"})
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	time.Sleep(1100 * time.Millisecond)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "agy"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "agy"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.limited,"); n != 1 {
		t.Fatalf("one agy quota line recorded %d times", n)
	}
}

func TestWatchRecordsACopilotSessionLimitOnceAndAQuietTurnWhenItIsSentAgain(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.startCopilot()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen = "● Session limit reached. Increase or unset the session limit to continue.\n\n❯\n"
	})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "copilot"})
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "copilot"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "copilot"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	got := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	if n := strings.Count(got, ",attempt.limited,"); n != 1 || !strings.Contains(got, "a1: Session limit reached. Increase or unset the session limit to continue.") {
		t.Fatalf("wait = %q", got)
	}
}

func TestWatchRecordsNoTurnWhileItCannotReadTheScreen(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen, rt.readFail = "done", claudeLimit, "internal" })
	defer func(d time.Duration) { *cli.Reconnect = d }(*cli.Reconnect)
	*cli.Reconnect = time.Millisecond
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() (n bool) {
		fx.rt.set(func(rt *fakeRuntime) { n = rt.readFailed >= 2 })
		return n
	})
	if events := turnEvents(t, fx); len(events) != 0 {
		t.Fatalf("a turn was recorded without its screen: %+v", events)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.readFail = "" })
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	if events := turnEvents(t, fx); len(events) != 0 {
		t.Fatalf("turn events = %+v", events)
	}
}

func TestWatchRecordsAQuietTurnAfterTheLimitClears(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = "● Fixed login\n\n> " })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.limited,"); n != 1 {
		t.Fatalf("attempt.limited recorded %d times, want 1", n)
	}
}

func TestALimitedTurnAfterADoneReportStillWakes(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", "Fixed login")
	cursor := field(fx.h.ok("orient"), "cursor")
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	got := fx.h.ok("wait", "--after", cursor, "--timeout", "5s")
	if !strings.Contains(got, ",attempt.limited,") {
		t.Fatalf("wait after a done report = %q", got)
	}
	idle, err := openStore(t, fx.h).EventsAfter(context.Background(), 0, []string{"attempt.idle"}, 1)
	if err != nil || len(idle) != 0 {
		t.Fatalf("a limited turn after a done report recorded attempt.idle: %+v, %v", idle, err)
	}
}

func TestWatchCatchesUpOnAnIdleTurnOnce(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", "Fixed login")
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "done" })
	stop = startWatch(t, fx)
	defer stop()
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	if events := turnEvents(t, fx); len(events) != 1 || events[0].Kind != "attempt.idle" {
		t.Fatalf("turn events across a restart = %+v", events)
	}
}

func longEvents(t *testing.T, fx *attemptFixture) []state.Event {
	t.Helper()
	events, err := openStore(t, fx.h).EventsAfter(context.Background(), 0, []string{"attempt.long"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestLongTurnRecordsButDoesNotWake(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	fx.h.advance(61 * time.Minute)
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
	waitTicks(t, fx)
	events := longEvents(t, fx)
	if len(events) != 1 || events[0].Kind != "attempt.long" || events[0].Detail != "a1: working for 60m" {
		t.Fatalf("a turn that kept working recorded attempt.long %v", events)
	}
	if woken(fx, "attempt.long") {
		t.Fatal("attempt.long woke the supervisor")
	}
	if out := fx.h.ok("orient", "--since", "0"); !strings.Contains(out, ",attempt.long,") {
		t.Fatalf("orient --since does not show the long turn: %q", out)
	}
}

func TestLongTurnResetsPerTurn(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	fx.h.advance(61 * time.Minute)
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
	publishStatus(fx, "2", "idle")
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	publishStatus(fx, "2", "working")
	eventually(t, func() bool {
		fx.h.advance(61 * time.Minute)
		return len(longEvents(t, fx)) == 2
	})
}

func TestAConfirmedBlockEndsTheLongTurn(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	fx.h.advance(61 * time.Minute)
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	publishStatus(fx, "2", "working")
	eventually(t, func() bool {
		fx.h.advance(61 * time.Minute)
		return len(longEvents(t, fx)) == 2
	})
}

func TestAOnePollBlockKeepsTheLongTurn(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	fx.h.advance(31 * time.Minute)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "blocked", "agent": "claude"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	fx.h.advance(30 * time.Minute)
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
	if woken(fx, "attempt.blocked") {
		t.Fatal("a one-poll block woke the supervisor")
	}
}

func TestShortTurnRecordsNoLongEvent(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	fx.h.advance(59 * time.Minute)
	waitTicks(t, fx)
	if events := longEvents(t, fx); len(events) != 0 {
		t.Fatalf("a turn shorter than the threshold recorded %v", events)
	}
}

func TestWatchCatchesUpOnATurnThatEndedAfterALongTurn(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--every", "30ms")
	fx.h.advance(61 * time.Minute)
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
	stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	stop = startWatch(t, fx, "--every", "30ms")
	defer stop()
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
}

func waitTicks(t *testing.T, fx *attemptFixture) {
	t.Helper()
	count := func() (n int) {
		fx.rt.set(func(rt *fakeRuntime) { n = rt.validations })
		return n
	}
	want := count() + 3
	eventually(t, func() bool { return count() >= want })
}

func TestRestartedWatchKeepsTheTurnClock(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.advance(2 * time.Hour)
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
	waitTicks(t, fx)
	if n := len(longEvents(t, fx)); n != 1 {
		t.Fatalf("a turn begun before the watcher started recorded attempt.long %d times", n)
	}
}

func TestRestartedWatchDoesNotRepeatALongTurn(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.advance(2 * time.Hour)
	stop := startWatch(t, fx, "--every", "30ms")
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
	stop()
	stop = startWatch(t, fx, "--every", "30ms")
	defer stop()
	waitTicks(t, fx)
	if n := len(longEvents(t, fx)); n != 1 {
		t.Fatalf("a restart after attempt.long recorded %d of them", n)
	}
}

func TestWatchSnapshotsOncePerDayAndKeepsSeven(t *testing.T) {
	fx := newAttemptFixture(t)
	dir := filepath.Join(fx.h.home, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	update := filepath.Join(dir, "hand.db.20200101T000000")
	if err := os.WriteFile(update, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hand-20260926.db.tmp"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	day := fx.h.clock()
	for i := range 10 {
		if i > 0 {
			fx.h.advance(24 * time.Hour)
		}
		path := filepath.Join(dir, "hand-"+day.AddDate(0, 0, i).Format("20060102")+".db")
		eventually(t, func() bool { _, err := os.Stat(path); return err == nil })
	}
	var want []string
	for i := 3; i < 10; i++ {
		want = append(want, "hand-"+day.AddDate(0, 0, i).Format("20060102")+".db")
	}
	want = append(want, "hand.db.20200101T000000")
	eventually(t, func() bool {
		var got []string
		des, _ := os.ReadDir(dir)
		for _, de := range des {
			got = append(got, de.Name())
		}
		return slices.Equal(got, want)
	})
	if _, err := os.Stat(update); err != nil {
		t.Fatal(err)
	}
}

func TestWatchPrunesSnapshotsWhenTodaysExists(t *testing.T) {
	fx := newAttemptFixture(t)
	dir := filepath.Join(fx.h.home, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	day := fx.h.clock()
	for i := range 9 {
		name := "hand-" + day.AddDate(0, 0, -i).Format("20060102") + ".db"
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stale := filepath.Join(dir, "hand-20250101.db.tmp")
	if err := os.WriteFile(stale, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	eventually(t, func() bool {
		des, _ := os.ReadDir(dir)
		return len(des) == 7
	})
	if _, err := os.Stat(stale); err == nil {
		t.Fatal("a stale .tmp survived")
	}
}

func TestWatchSnapshotsWhileReconcileFails(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.set(func(rt *fakeRuntime) { rt.validateFail = true })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan string, 1)
	go func() {
		out, _, _ := fx.h.runCtx(ctx, "watch", "--every", "30ms")
		done <- out
	}()
	eventually(t, func() bool {
		m, _ := filepath.Glob(filepath.Join(fx.h.home, "backups", "hand-*.db"))
		return len(m) == 1
	})
	cancel()
	if out := <-done; !strings.Contains(out, "validate down") {
		t.Fatalf("reconcile did not fail: %q", out)
	}
}

func TestWatchPruneKeepsGoingAfterAFailedRemovalAndNamesIt(t *testing.T) {
	fx := newAttemptFixture(t)
	dir := filepath.Join(fx.h.home, "backups")
	stuck := filepath.Join(dir, "hand-20240101.db.tmp")
	if err := os.MkdirAll(filepath.Join(stuck, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	day := fx.h.clock()
	for i := range 9 {
		name := "hand-" + day.AddDate(0, 0, -i).Format("20060102") + ".db"
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stop := startWatch(t, fx, "--every", "30ms")
	eventually(t, func() bool {
		m, _ := filepath.Glob(filepath.Join(dir, "hand-*.db"))
		return len(m) == 7
	})
	out, _ := stop()
	if !strings.Contains(out, "snapshot prune: ") || strings.Contains(out, "observed: \"snapshot: ") {
		t.Fatalf("watch out = %q", out)
	}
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

func TestWatchRecordsAnAPIErrorTurnAsQuiet(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen = "● API Error: Connection lost mid-response. The response above may be\n  incomplete.\n\n> "
	})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	got := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	if !strings.Contains(got, `,attempt.quiet,t1,"a1: api error: API Error: Connection lost mid-response`) {
		t.Fatalf("wait = %q", got)
	}
}

func TestATurnSignalOfAStoppedAttemptDoesNotWake(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	publishBlocked(fx, "2", "claude")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	fx.h.ok("attempt", "stop", "a1")
	if out := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); strings.Contains(out, "attempt.") {
		t.Fatalf("a stopped attempt's block still wakes: %q", out)
	}
	if out := fx.h.ok("orient"); !strings.Contains(out, "attempt.blocked") {
		t.Fatalf("the block left the timeline: %q", out)
	}
}

const opencodePermission = "△ Permission required\n  bash: rm -rf build\n  Allow once\n  Allow always\n  Deny\n"

func opencodeSubagent(t *testing.T, fx *attemptFixture, hang ...string) func(running bool) string {
	t.Helper()
	return opencodeSubagentIdle(t, fx, 2*time.Hour, hang...)
}

func opencodeSubagentIdle(t *testing.T, fx *attemptFixture, idle time.Duration, hang ...string) func(running bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sessions.json")
	fx.opencodeSession(map[string]string{"messages": "user", "sessions": path, "tui": "1", "sessionsleep": strings.Join(hang, "")})
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = opencodeWorking80x24, "working" })
	fx.h.ok("attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1")
	session := regexp.MustCompile(`ses_hand[0-9a-f]{26}`).FindString(fx.h.ok("attempt", "show", "a1"))
	return func(running bool) string {
		fx.h.mu.Lock()
		now := fx.h.now.Add(idle).UnixMilli()
		fx.h.mu.Unlock()
		child := fmt.Sprintf(`{"id":"ses_child","parentID":%q,"time":{"updated":%d,"idle":%d}}`, session, now, now)
		if running {
			child = fmt.Sprintf(`{"id":"ses_child","parentID":%q,"time":{"updated":%d}}`, session, now)
		}
		list := fmt.Sprintf(`{"data":[{"id":%q,"time":{"updated":%d,"idle":%d}},%s]}`, session, now-1000, now, child)
		if err := os.WriteFile(path, []byte(list), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
}

func TestOpencodeTurnEndWhileASubagentRunsIsHeldUntilItFinishes(t *testing.T) {
	fx := newAttemptFixture(t)
	subagent := opencodeSubagent(t, fx)
	subagent(true)
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	time.Sleep(1500 * time.Millisecond)
	if woken(fx, "attempt.quiet") || len(turnEvents(t, fx)) != 0 {
		t.Fatalf("a turn end while a subagent runs was recorded: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
	subagent(false)
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestALongOpencodeTurnHeldForASubagentStillRecordsLong(t *testing.T) {
	fx := newAttemptFixture(t)
	subagent := opencodeSubagent(t, fx)
	subagent(true)
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	time.Sleep(300 * time.Millisecond)
	fx.h.advance(61 * time.Minute)
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
	if woken(fx, "attempt.quiet") {
		t.Fatalf("a held turn was recorded quiet: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
}

func TestOpencodeTurnEndIsQuietWhenTheBusyCheckFails(t *testing.T) {
	fx := newAttemptFixture(t)
	opencodeSubagent(t, fx)
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestOpencodeTurnEndIsQuietWhenTheBusyCheckHangs(t *testing.T) {
	wait := *cli.APICheckWait
	*cli.APICheckWait = 300 * time.Millisecond
	t.Cleanup(func() { *cli.APICheckWait = wait })
	fx := newAttemptFixture(t)
	opencodeSubagent(t, fx, "1h")(true)
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestOpencodeBlockedAndExitedStillWakeWhileASubagentRuns(t *testing.T) {
	fx := newAttemptFixture(t)
	opencodeSubagent(t, fx)(true)
	stop := startWatch(t, fx, "--every", "1h")
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	time.Sleep(500 * time.Millisecond)
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint, rt.screen = "blocked", "Allow once", opencodePermission })
	publishBlocked(fx, "2", "opencode")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	fx.rt.exitAll()
	fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": "2", "terminal_id": "term-1", "server_generation": "gen-1"})
	eventually(t, func() bool { return woken(fx, "attempt.exited") })
	if woken(fx, "attempt.quiet") || len(turnEvents(t, fx)) != 0 {
		t.Fatalf("a held turn was recorded: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
}

func holdAnIdleTurn(t *testing.T, fx *attemptFixture) {
	t.Helper()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	time.Sleep(700 * time.Millisecond)
}

func TestHeldIdleTurnSurvivesAReconnect(t *testing.T) {
	fx := newAttemptFixture(t)
	subagent := opencodeSubagent(t, fx)
	subagent(true)
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	holdAnIdleTurn(t, fx)
	fx.rt.srv.DropSubscribers()
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	time.Sleep(700 * time.Millisecond)
	if woken(fx, "attempt.quiet") || len(turnEvents(t, fx)) != 0 {
		t.Fatalf("a reconnect released a held turn: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
	subagent(false)
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestHeldIdleTurnThatEndsDuringAReconnectIsStillRecorded(t *testing.T) {
	fx := newAttemptFixture(t)
	subagent := opencodeSubagent(t, fx)
	subagent(true)
	stop := startWatch(t, fx, "--every", "1h")
	defer stop()
	holdAnIdleTurn(t, fx)
	subagent(false)
	fx.rt.srv.DropSubscribers()
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestHeldIdleTurnThatEndsWhileTheWatcherIsDownIsStillRecorded(t *testing.T) {
	fx := newAttemptFixture(t)
	subagent := opencodeSubagent(t, fx)
	subagent(true)
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	holdAnIdleTurn(t, fx)
	stop()
	subagent(false)
	stop = startWatch(t, fx, "--every", "100ms")
	defer stop()
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestHeldIdleTurnSurvivesAWatcherRestart(t *testing.T) {
	fx := newAttemptFixture(t)
	subagent := opencodeSubagent(t, fx)
	subagent(true)
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	holdAnIdleTurn(t, fx)
	stop()
	stop = startWatch(t, fx, "--every", "100ms")
	defer stop()
	time.Sleep(700 * time.Millisecond)
	if woken(fx, "attempt.quiet") || len(turnEvents(t, fx)) != 0 {
		t.Fatalf("a restart released a held turn: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
	subagent(false)
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestHeldIdleTurnKeepsItsClockAcrossAWatcherRestart(t *testing.T) {
	fx := newAttemptFixture(t)
	opencodeSubagent(t, fx)(true)
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	holdAnIdleTurn(t, fx)
	stop()
	stop = startWatch(t, fx, "--every", "100ms")
	defer stop()
	time.Sleep(700 * time.Millisecond)
	fx.h.advance(61 * time.Minute)
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
	if woken(fx, "attempt.quiet") {
		t.Fatalf("a held turn was recorded quiet: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
}

func TestAnIdleOpencodeWorkerWithoutASubagentIsLeftAloneAfterARestart(t *testing.T) {
	fx := newAttemptFixture(t)
	opencodeSubagentIdle(t, fx, -time.Hour)(false)
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	time.Sleep(700 * time.Millisecond)
	if woken(fx, "attempt.quiet") || len(turnEvents(t, fx)) != 0 {
		t.Fatalf("a restart recorded an idle worker: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint, rt.screen = "blocked", "Allow once", opencodePermission })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "blocked", "agent": "opencode"})
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
}

func TestAnIdleOpencodeWorkerWithASubagentIsHeldAfterARestart(t *testing.T) {
	fx := newAttemptFixture(t)
	subagent := opencodeSubagent(t, fx)
	subagent(true)
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	time.Sleep(700 * time.Millisecond)
	if woken(fx, "attempt.quiet") || len(turnEvents(t, fx)) != 0 {
		t.Fatalf("a restart recorded a held worker: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
	fx.h.advance(61 * time.Minute)
	eventually(t, func() bool { return len(longEvents(t, fx)) == 1 })
}

func TestAnOlderBusyListDoesNotReleaseANewerHold(t *testing.T) {
	fx := newAttemptFixture(t)
	subagent := opencodeSubagent(t, fx, "1s")
	started := subagent(true) + ".started"
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	time.Sleep(300 * time.Millisecond)
	if err := os.Remove(started); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	eventually(t, func() bool { _, err := os.Stat(started); return err == nil })
	fx.h.advance(time.Second)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	time.Sleep(300 * time.Millisecond)
	subagent(false)
	time.Sleep(1200 * time.Millisecond)
	if woken(fx, "attempt.quiet") || len(turnEvents(t, fx)) != 0 {
		t.Fatalf("a list fetched before the hold released it: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestOpencodeHoldSurvivesOneFailedBusyCheck(t *testing.T) {
	fx := newAttemptFixture(t)
	subagent := opencodeSubagent(t, fx)
	failOnce := subagent(true) + ".failonce"
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	if err := os.WriteFile(failOnce, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	eventually(t, func() bool { _, err := os.Stat(failOnce); return errors.Is(err, os.ErrNotExist) })
	time.Sleep(1500 * time.Millisecond)
	if woken(fx, "attempt.quiet") || len(turnEvents(t, fx)) != 0 {
		t.Fatalf("one failed busy check released a held turn: %s", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"))
	}
	subagent(false)
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
}

func TestACopilotLaunchNoteSurvivesAWatcherStart(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.startCopilot()
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	note := `copilot does not have model "x" and runs on auto instead; check the screen`
	if err := openStore(t, fx.h).NoteAttempt(context.Background(), 1, "blocked", note); err != nil {
		t.Fatal(err)
	}
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	time.Sleep(1500 * time.Millisecond)
	if out := fx.h.ok("orient"); !strings.Contains(out, `a1 running blocked: copilot does not have model`) {
		t.Fatalf("orient = %q", out)
	}
}

func TestWatchRecordsACodexQuestionInTheBlockedEvent(t *testing.T) {
	fx := newAttemptFixture(t)
	codexCache(t, fx.h)
	fx.h.ok("attempt", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--prompt-file", fx.brief, "t1")
	stop := startWatch(t, fx)
	defer stop()
	screen, err := os.ReadFile(filepath.Join("..", "harness", "testdata", "codex-question.txt"))
	if err != nil {
		t.Fatal(err)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint, rt.screen = "blocked", "", string(screen) })
	publishBlocked(fx, "2", "codex")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	got := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	if !strings.Contains(got, "a1: question: I can finish this two ways. Should the migration keep the old column or drop it?") {
		t.Fatalf("events = %q", got)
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
