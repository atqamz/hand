package cli_test

import (
	"strings"
	"testing"
)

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
