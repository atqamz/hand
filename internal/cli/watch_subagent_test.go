package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
)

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
	handled := watchedEvents(t, fx)
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	fx.rt.srv.Publish("test.after_first_pass", nil)
	handled("test.after_first_pass", 1)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "opencode"})
	handled("pane.agent_status_changed", 1)
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "opencode"})
	handled("pane.agent_status_changed", 1)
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
	stop := startWatch(t, fx, "--every", "100ms")
	defer stop()
	holdAnIdleTurn(t, fx)
	away, back := make(chan struct{}, 8), make(chan struct{})
	release := sync.OnceFunc(func() { close(back) })
	defer release()
	fx.rt.srv.Handle("events.subscribe", func(json.RawMessage) (any, error) {
		away <- struct{}{}
		<-back
		return map[string]any{"type": "subscription_started", "replayed": 0}, nil
	})
	fx.rt.srv.DropSubscribers()
	eventually(t, func() bool { return len(away) > 0 })
	if woken(fx, "attempt.quiet") {
		t.Fatal("the held turn was recorded before the stream was lost")
	}
	subagent(false)
	release()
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
	if err := openStore(t, fx.h).NoteAttempt(context.Background(), 1, "turn_started", ""); err != nil {
		t.Fatal(err)
	}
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
