package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
)

func TestWatchRunsTheNotifyCommandForADecision(t *testing.T) {
	fx := newAttemptFixture(t)
	desktop := fakeNotify(t, fx)
	log := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, fx.h.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": log})
	bin, err := json.Marshal(filepath.Join(fx.h.vars["PATH"], "hand-notify"))
	if err != nil {
		t.Fatal(err)
	}
	policy := `{"notify":[` + string(bin) + `,"--title","a b; $(x)"]}`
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
	stop := startWatch(t, fx, "--every", "1h")
	defer stop()
	fx.rt.srv.Publish("terminal.output_ready", map[string]any{"terminal_id": "t2"})
	waitHandled("terminal.output_ready", 1)
	fx.h.ok("decision", "ask", "t1", "Keep the old cookie name?")
	eventually(t, func() bool {
		rows, err := st.Alerts(context.Background())
		return err == nil && len(rows) == 1
	})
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
	stop := startWatch(t, fx, "--every", "1h")
	defer stop()
	fx.rt.srv.Publish("terminal.output_ready", map[string]any{"terminal_id": "t2"})
	waitHandled("terminal.output_ready", 1)
	fx.h.ok("decision", "ask", "t1", "Keep it?")
	fx.h.ok("decision", "answer", "d1", "yes")
	eventually(t, func() bool { return len(fx.rt.prompts()) == 1 })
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

func TestWatchIsNotBlockedByASlowNotifier(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("desktop notifications are Unix-only")
	}
	fx := newAttemptFixture(t)
	dir := t.TempDir()
	log, gate := filepath.Join(dir, "notify.log"), filepath.Join(dir, "release")
	fakebin.Install(t, fx.h.vars["PATH"], notifierName(), "fake", map[string]string{"on --help": "", "gate": gate, "log": log})
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	publishBlocked(fx, "2", "claude")
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	writeFiles(t, dir, map[string]string{"release": ""})
	stop()
	got, _ := os.ReadFile(log)
	if !strings.Contains(string(got), "a1 blocked") {
		t.Fatalf("the watcher waited for a notifier until its timeout: %q", got)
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

func TestWatchReportsAFailingNotifyCommandOncePerRunOfFailures(t *testing.T) {
	fx := newAttemptFixture(t)
	dir := t.TempDir()
	log, broken := filepath.Join(dir, "notify.log"), filepath.Join(dir, "broken")
	fakebin.Install(t, fx.h.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": log, "fail": broken})
	if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(`{"notify":["hand-notify","--topic","s3cret"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	stop := startWatch(t, fx, "--every", "50ms")
	defer stop()
	asked := 0
	send := func(fails bool) {
		t.Helper()
		if fails {
			if err := os.WriteFile(broken, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(broken); err != nil {
			t.Fatal(err)
		}
		asked++
		fx.h.ok("decision", "ask", "t1", fmt.Sprintf("Question %d?", asked))
		eventually(t, func() bool {
			b, _ := os.ReadFile(log)
			return strings.Count(string(b), "\n") == asked
		})
	}
	row := func() [2]string {
		out, _, _ := fx.h.run("doctor")
		return checkRows(t, out)["notify"]
	}
	send(true)
	eventually(t, func() bool { return row()[0] == "warn" })
	if fix := row()[1]; !strings.Contains(fix, "exit status 3") || strings.Contains(fix, "s3cret") || strings.Contains(fix, "hand-notify") || strings.Contains(fix, "topic") {
		t.Fatalf("notify row = %q", fix)
	}
	send(true)
	send(false)
	eventually(t, func() bool { return row()[0] == "" })
	send(true)
	eventually(t, func() bool { return row()[0] == "warn" })
	all, _ := stop()
	if strings.Count(all, "notify: the command failed: exit status 3") != 2 || strings.Contains(all, "s3cret") || strings.Contains(all, "no such topic") {
		t.Fatalf("watch out = %q", all)
	}
}

func TestWatchSaysWhyANotifyProgramIsNotRun(t *testing.T) {
	fx := newAttemptFixture(t)
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(fx.h.home, "notify.failed")
	stop := startWatch(t, fx, "--every", "50ms")
	defer stop()
	const byPath = "it is not an executable file at an absolute path"
	for i, tc := range []struct{ name, why string }{
		{filepath.Join(dir, "absent"), byPath},
		{plain, byPath},
		{"./notify.sh", byPath},
		{"no-such-notify", "not found on PATH"},
	} {
		argv, err := json.Marshal([]string{tc.name})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(`{"notify":`+string(argv)+`}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(record); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		fx.h.ok("decision", "ask", "t1", fmt.Sprintf("Question %d?", i))
		var got string
		eventually(t, func() bool {
			b, _ := os.ReadFile(record)
			got = string(b)
			return strings.HasSuffix(got, "\n")
		})
		if !strings.HasSuffix(got, " "+tc.why+"\n") || strings.Contains(got, tc.name) {
			t.Errorf("%s: record = %q, want %q", tc.name, got, tc.why)
		}
	}
}
