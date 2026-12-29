package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/state"
)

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
	st := openStore(t, fx.h)
	alerts, err := st.Alerts(context.Background())
	if err != nil || slices.ContainsFunc(alerts, func(a state.Alert) bool { return a.Ref == "a1" }) {
		t.Fatalf("a long turn alerted the operator: %+v, %v", alerts, err)
	}
	const token = "long-turn-token"
	req := httptest.NewRequest("GET", "/api/v1/status", nil)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	board.New(st, token, board.Options{Controls: true, Home: fx.h.home, Now: fx.h.clock}).ServeHTTP(rec, req)
	var status struct{ Data board.APIStatus }
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d %s, %v", rec.Code, rec.Body, err)
	}
	if slices.ContainsFunc(status.Data.Needs.Items, func(n board.APINeed) bool { return n.Ref == "a1" }) {
		t.Fatalf("a long turn needs the operator: %+v", status.Data.Needs.Items)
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
