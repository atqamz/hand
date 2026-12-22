package cli_test

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
)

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
