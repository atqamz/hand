package cli_test

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

const noAlert = `CREATE TRIGGER no_alert BEFORE INSERT ON alert BEGIN SELECT RAISE(ABORT, 'no room'); END`

func waitAlerts(t *testing.T, fx *attemptFixture, n int) {
	t.Helper()
	eventually(t, func() bool { return len(alertRows(t, fx)) >= n })
}

func alertRefs(t *testing.T, fx *attemptFixture) string {
	t.Helper()
	var refs []string
	for _, a := range alertRows(t, fx) {
		refs = append(refs, a.Kind+" "+a.Ref)
	}
	return strings.Join(refs, ",")
}

func TestWatchAlertsADecisionAskedWhileDownOnceAcrossRestarts(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.h.ok("decision", "ask", "t1", "Keep the old cookie name?")
	stop := startWatch(t, fx, "--every", "1h")
	waitAlerts(t, fx, 1)
	stop()
	for i := range 2 {
		stop = startWatch(t, fx, "--every", "1h")
		fx.h.ok("decision", "ask", "t1", "Barrier "+string(rune('a'+i))+"?")
		waitAlerts(t, fx, 2+i)
		stop()
	}
	if got := alertRefs(t, fx); got != "decision.asked d1,decision.asked d2,decision.asked d3" {
		t.Fatalf("alerts = %s", got)
	}
}

func TestWatchAlertsAnExitAnotherCommandRecordedFirstOnce(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.exitAll()
	if out := fx.h.ok("attempt", "show", "a1"); !strings.Contains(out, "exited") {
		t.Fatalf("attempt show = %q", out)
	}
	stop := startWatch(t, fx, "--every", "1h")
	waitAlerts(t, fx, 1)
	stop()
	stop = startWatch(t, fx, "--every", "1h")
	fx.h.ok("decision", "ask", "t1", "Barrier?")
	waitAlerts(t, fx, 2)
	stop()
	if got := alertRefs(t, fx); got != "attempt.exited a1,decision.asked d1" {
		t.Fatalf("alerts = %s", got)
	}
}

func TestWatchAlertsAnExitRecordedByAnotherCommandWhileRunning(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx, "--every", "1h")
	defer stop()
	fx.rt.exitAll()
	fx.h.ok("attempt", "show", "a1")
	waitAlerts(t, fx, 1)
	if got := alertRefs(t, fx); got != "attempt.exited a1" {
		t.Fatalf("alerts = %s", got)
	}
}

func TestWatchRecordsARefusedAlertLaterAndNotifiesOnce(t *testing.T) {
	fx := newAttemptFixture(t)
	notes := fakeNotify(t, fx)
	fx.start()
	fx.awaitWorker()
	var checks atomic.Int64
	fx.rt.srv.Handle("terminal.backend.validate", func(p json.RawMessage) (any, error) {
		checks.Add(1)
		return fx.rt.validate(p)
	})
	secretSQL(t, fx.h.home, noAlert)
	stop := startWatch(t, fx, "--every", "20ms")
	rounds := func() {
		want := checks.Load() + 5
		eventually(t, func() bool { return checks.Load() >= want })
	}
	status := func(to string) {
		fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = to, "Do you want to proceed?" })
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": to, "agent": "claude"})
	}
	sent := func(text string) int {
		log, _ := os.ReadFile(notes)
		return strings.Count(string(log), text)
	}
	status("blocked")
	eventually(t, func() bool { return woken(fx, "attempt.blocked") })
	status("working")
	status("done")
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	rounds()
	if runtime.GOOS != "windows" {
		eventually(t, func() bool { return sent("a1 blocked:") == 1 && sent("a1 quiet:") == 1 })
	}
	if got := alertRefs(t, fx); got != "" {
		t.Fatalf("alerts while the record fails = %s", got)
	}
	secretSQL(t, fx.h.home, `DROP TRIGGER no_alert`)
	waitAlerts(t, fx, 2)
	secretSQL(t, fx.h.home, noAlert)
	status("working")
	status("blocked")
	status("blocked")
	eventually(t, func() bool { return eventCount(t, fx.h.home, "attempt.blocked") == 2 })
	rounds()
	secretSQL(t, fx.h.home, `DROP TRIGGER no_alert`)
	waitAlerts(t, fx, 3)
	rounds()
	out, _ := stop()
	if got := alertRefs(t, fx); got != "attempt.blocked a1,attempt.quiet a1,attempt.blocked a1" {
		t.Fatalf("alerts = %s", got)
	}
	if n := strings.Count(out, "alert feed: "); n != 2 {
		t.Fatalf("%d lines for two runs of failures:\n%s", n, out)
	}
	if runtime.GOOS != "windows" && (sent("a1 blocked:") != 2 || sent("a1 quiet:") != 1) {
		t.Fatalf("notified %d blocks and %d quiet turns", sent("a1 blocked:"), sent("a1 quiet:"))
	}
}
