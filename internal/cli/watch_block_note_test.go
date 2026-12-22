package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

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
