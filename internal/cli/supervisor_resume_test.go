package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
)

func TestSupervisorResumeContinuesTheSession(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	if _, errOut, code := h.run("supervisor", "resume"); code != 3 || !strings.Contains(errOut, "supervisor start") {
		t.Fatalf("resume with none code=%d stderr=%q", code, errOut)
	}
	startClaudeSupervisor(h)
	session := rt.lastCreate().Command[3]
	cursor := regexp.MustCompile(`wake_cursor: [0-9]+`).FindString(h.ok("supervisor", "show"))
	h.ok("supervisor", "stop")
	has(t, "resume", h.ok("supervisor", "resume"), "supervisor: s2", "status: running", "session: "+session)
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s2", "resumes: s1")
	if !strings.Contains(h.ok("orient"), "supervisor: s2 claude sonnet low running (resumes s1)") {
		t.Fatal("orient must name the live supervisor and the ref its session's launch prompt used")
	}
	argv := rt.lastCreate().Command
	if !slices.Equal(argv[1:], []string{"--dangerously-skip-permissions", "--resume", session, "--model", "sonnet", "--effort", "low"}) {
		t.Fatalf("argv = %q", argv)
	}
	has(t, "show", h.ok("supervisor", "show"), cursor)
	if got := rt.prompts(); !slices.Equal(got, []string{"[hand v1 resume] you are now s2 (resumes s1)"}) {
		t.Fatalf("prompts = %q", got)
	}
	if _, _, code := h.run("supervisor", "resume"); code != 3 {
		t.Fatalf("resume while live code=%d", code)
	}
}

func moveSupervisorFleet(t *testing.T, h *harness) string {
	t.Helper()
	return moveSupervisorFleetTo(t, h, "fleet-personal")
}

func moveSupervisorFleetTo(t *testing.T, h *harness, name string) string {
	t.Helper()
	h.advance(time.Minute)
	dest := filepath.Join(filepath.Dir(h.home), name)
	h.ok("fleet", "move", "--from", h.home, "--yes", dest)
	h.home, h.cwd = dest, dest
	return dest
}

func TestSupervisorResumeStartsFreshAfterTheFleetMoved(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	startClaudeSupervisor(h)
	first := rt.lastCreate().Command[3]
	old := h.home
	h.ok("supervisor", "stop")
	dest := moveSupervisorFleet(t, h)
	out := h.ok("supervisor", "resume")
	argv := rt.lastCreate().Command
	if slices.Contains(argv, "--resume") || slices.Contains(argv, first) {
		t.Fatalf("argv = %q, want a fresh session, not %s", argv, first)
	}
	if len(argv) < 4 || argv[2] != "--session-id" || argv[3] == "" || argv[3] == first {
		t.Fatalf("argv = %q, want a new --session-id", argv)
	}
	fresh := argv[3]
	has(t, "resume", out, "supervisor: s2", "status: running", "session: "+fresh)
	why := field(out, "fresh")
	if !strings.Contains(why, "continues s1") || !strings.Contains(why, "moved from "+old+" to "+dest) {
		t.Fatalf("fresh = %q", why)
	}
	if prompt := argv[len(argv)-1]; !strings.Contains(prompt, "You continue s1, whose session cannot resume after the fleet moved from "+old+" to "+dest) {
		t.Fatalf("prompt = %q", prompt)
	}
	show := h.ok("supervisor", "show")
	has(t, "show", show, "supervisor: s2", "session: "+fresh)
	if got := field(show, "fresh"); got != why {
		t.Fatalf("show fresh = %q, want %q", got, why)
	}
}

func TestSupervisorResumeKeepsASessionStartedAfterTheMove(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	moveSupervisorFleet(t, h)
	h.advance(time.Minute)
	startClaudeSupervisor(h)
	session := rt.lastCreate().Command[3]
	h.ok("supervisor", "stop")
	out := h.ok("supervisor", "resume")
	argv := rt.lastCreate().Command
	if !slices.Contains(argv, "--resume") || !slices.Contains(argv, session) {
		t.Fatalf("argv = %q, want --resume %s", argv, session)
	}
	if why := field(out, "fresh"); why != "" {
		t.Fatalf("fresh = %q, want none", why)
	}
}

func TestSupervisorResumeReplacesASessionThatPredatesTheMove(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	startClaudeSupervisor(h)
	session := rt.lastCreate().Command[3]
	h.ok("supervisor", "stop")
	moveSupervisorFleet(t, h)
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"claude"}, Session: session})
	if err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 1, StartMarker: "m"}); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if _, err := st.EndSupervisor(ctx, sup.ID, state.AttemptExited, "terminal exited"); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	out := h.ok("supervisor", "resume")
	argv := rt.lastCreate().Command
	if slices.Contains(argv, "--resume") || slices.Contains(argv, session) {
		t.Fatalf("argv = %q, want a fresh session, not %s", argv, session)
	}
	if why := field(out, "fresh"); !strings.Contains(why, "continues s2") {
		t.Fatalf("fresh = %q", why)
	}
}

func TestSupervisorResumeAfterAFailedFreshStartSucceeds(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	startClaudeSupervisor(h)
	h.ok("supervisor", "stop")
	moveSupervisorFleet(t, h)
	rt.srv.Handle("terminal.backend.create", func(json.RawMessage) (any, error) {
		return nil, fakeuhp.Fail{Code: "spawn_failed", Message: "no pty"}
	})
	if _, errOut, code := h.run("supervisor", "resume"); code == 0 {
		t.Fatalf("failed fresh resume code=0 stderr=%q", errOut)
	}
	rt.srv.Handle("terminal.backend.create", rt.create)
	out := h.ok("supervisor", "resume")
	argv := rt.lastCreate().Command
	if slices.Contains(argv, "--resume") {
		t.Fatalf("argv = %q, want a fresh session", argv)
	}
	has(t, "resume", out, "supervisor: s3", "status: running")
	if why := field(out, "fresh"); !strings.Contains(why, "continues s1") {
		t.Fatalf("fresh = %q", why)
	}
}

func wakeCursor(t *testing.T, h *harness) int64 {
	t.Helper()
	m := regexp.MustCompile(`wake_cursor: ([0-9]+)`).FindStringSubmatch(h.ok("supervisor", "show"))
	if m == nil {
		t.Fatal("supervisor show has no wake_cursor")
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func watchSupervisor(t *testing.T, h *harness, rt *fakeRuntime, flags ...string) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.runCtx(ctx, append([]string{"watch"}, flags...)...)
	}()
	eventually(t, func() bool { return rt.srv.Subscribers() == 1 })
	stop := sync.OnceFunc(func() {
		cancel()
		<-done
		eventually(t, func() bool { return rt.srv.Subscribers() == 0 })
	})
	t.Cleanup(stop)
	return stop
}

func TestSupervisorFreshStartKeepsPendingWakes(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	startClaudeSupervisor(h)
	cursor := wakeCursor(t, h)
	h.ok("supervisor", "stop")
	st := openStore(t, h)
	if err := st.NoteSupervisor(context.Background(), 1, "stalled", "idle 20m"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	moveSupervisorFleet(t, h)
	out := h.ok("supervisor", "resume")
	if why := field(out, "fresh"); !strings.Contains(why, "continues s1") {
		t.Fatalf("fresh = %q", why)
	}
	if got := wakeCursor(t, h); got != cursor {
		t.Fatalf("wake_cursor = %d, want the old %d", got, cursor)
	}
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	stop := watchSupervisor(t, h, rt, "--every", "1h")
	eventually(t, func() bool { return len(rt.prompts()) == 1 })
	stop()
	if wake := rt.prompts()[0]; !strings.HasPrefix(wake, "[hand v1 wake]\n") || !strings.Contains(wake, "supervisor.stalled s1: idle 20m") {
		t.Fatalf("wake = %q", wake)
	}
	if got := wakeCursor(t, h); got <= cursor {
		t.Fatalf("wake_cursor = %d after delivery, want more than %d", got, cursor)
	}
}

func TestSupervisorStartKeepsPendingWakes(t *testing.T) {
	fx := newAttemptFixture(t)
	startClaudeSupervisor(fx.h)
	fx.h.ok("decision", "ask", "t1", "Keep it?")
	fx.h.ok("decision", "answer", "d1", "yes")
	cursor := wakeCursor(t, fx.h)
	fx.h.ok("supervisor", "stop")
	fx.h.ok("supervisor", "start")
	if got := wakeCursor(t, fx.h); got != cursor {
		t.Fatalf("wake_cursor = %d, want the old %d", got, cursor)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "idle", "" })
	stop := startWatch(t, fx, "--every", "1h")
	eventually(t, func() bool { return len(fx.rt.prompts()) == 1 })
	stop()
	if wake := fx.rt.prompts()[0]; !strings.HasPrefix(wake, "[hand v1 wake]\n") || !strings.Contains(wake, "\ndecision.answered d1 (t1 \"Fix login\")") {
		t.Fatalf("wake = %q", wake)
	}
}

func TestSwitchingHarnessKeepsPendingWakes(t *testing.T) {
	setWait(t, cli.PrefillWait, 600*time.Millisecond)
	fx := newAttemptFixture(t)
	startClaudeSupervisor(fx.h)
	cursor := wakeCursor(t, fx.h)
	fx.h.ok("wake", "--after", "30m", "--note", "check PR 909")
	fx.h.advance(30 * time.Minute)
	st := openStore(t, fx.h)
	fired, err := st.FireTimers(context.Background())
	if err != nil || len(fired) != 1 {
		t.Fatalf("fire = %q, %v", fired, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "idle", "" })
	fx.h.ok("supervisor", "switch", "--harness", "opencode")
	if got := wakeCursor(t, fx.h); got != cursor {
		t.Fatalf("wake_cursor = %d, want the old %d", got, cursor)
	}
	stop := startWatch(t, fx, "--every", "1h")
	eventually(t, func() bool { return len(fx.rt.prompts()) == 1 })
	stop()
	if wake := fx.rt.prompts()[0]; !strings.HasPrefix(wake, "[hand v1 wake]\n") || !strings.Contains(wake, "\ntimer.fired w1: check PR 909") {
		t.Fatalf("wake = %q", wake)
	}
}

func TestSupervisorResumeStartsFreshAfterASecondMove(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	origin := h.home
	startClaudeSupervisor(h)
	h.ok("supervisor", "stop")
	first := moveSupervisorFleet(t, h)
	has(t, "start", h.ok("supervisor", "start"), "supervisor: s2", "status: running")
	session := rt.lastCreate().Command[3]
	h.ok("supervisor", "stop")
	dest := moveSupervisorFleetTo(t, h, "fleet-archive")
	out := h.ok("supervisor", "resume")
	argv := rt.lastCreate().Command
	if slices.Contains(argv, "--resume") || slices.Contains(argv, session) {
		t.Fatalf("argv = %q, want a fresh session, not %s", argv, session)
	}
	why := field(out, "fresh")
	if !strings.Contains(why, "continues s2") || !strings.Contains(why, "moved from "+first+" to "+dest) {
		t.Fatalf("fresh = %q", why)
	}
	if strings.Contains(why, "moved from "+origin) {
		t.Fatalf("fresh = %q, want the second move", why)
	}
}

func TestAnOmpSupervisorStartsFreshAfterTheMove(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	has(t, "start", h.ok("supervisor", "start", "--harness", "omp", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--effort", "low"), "supervisor: s1", "status: running")
	argv := rt.lastCreate().Command
	prompt := argv[len(argv)-1]
	h.ok("supervisor", "stop")
	old := h.home
	dest := moveSupervisorFleet(t, h)
	id := "01a1abdf-088f-707d-8973-c784c54b54ee"
	ompConversation(t, ompSessions(t, h), id, h.home, prompt, time.Now())
	out := h.ok("supervisor", "resume")
	got := rt.lastCreate().Command
	if slices.Contains(got, "--resume") || slices.Contains(got, id) {
		t.Fatalf("argv = %q, want a fresh session, not %s", got, id)
	}
	if !strings.Contains(got[len(got)-1], "You continue s1") {
		t.Fatalf("prompt = %q", got[len(got)-1])
	}
	why := field(out, "fresh")
	if !strings.Contains(why, "continues s1") || !strings.Contains(why, "moved from "+old+" to "+dest) {
		t.Fatalf("fresh = %q", why)
	}
}

func TestAnOmpSupervisorWithoutAKnownSessionStartsFreshAfterTheMove(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	has(t, "start", h.ok("supervisor", "start", "--harness", "omp", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--effort", "low"), "supervisor: s1")
	h.ok("supervisor", "stop")
	old := h.home
	dest := moveSupervisorFleet(t, h)
	out := h.ok("supervisor", "resume")
	got := rt.lastCreate().Command
	if slices.Contains(got, "--resume") {
		t.Fatalf("argv = %q, want a fresh session", got)
	}
	if why := field(out, "fresh"); !strings.Contains(why, "continues s1") || !strings.Contains(why, "moved from "+old+" to "+dest) {
		t.Fatalf("fresh = %q", why)
	}
}

func TestAFreshResumeAcceptsTheNewFoldersTrust(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	startClaudeSupervisor(h)
	h.ok("supervisor", "stop")
	moveSupervisorFleet(t, h)
	rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.keyScreens = claudeTrustScreen(h.home), []string{claudeTrustScreenYes(h.home), "> \n"}
	})
	out := h.ok("supervisor", "resume")
	has(t, "resume", out, "supervisor: s2", "fresh:", "trust: accepted")
	if !slices.Equal(rt.keysSent(), []string{"down", "enter"}) {
		t.Fatalf("keys = %q", rt.keysSent())
	}
}

func TestAutoresumeSettlesAFreshLaunchAfterTheMove(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.srv.SetGeneration("gen-2")
	st := openStore(t, h)
	stop := startWatch(t, &attemptFixture{h: h, rt: rt}, "--every", "1h")
	eventually(t, func() bool {
		sup, _, err := st.LatestSupervisor(context.Background())
		return err == nil && sup.Status == "interrupted"
	})
	stop()
	rt.exitAll()
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	moveSupervisorFleet(t, h)
	policy := `{"supervisor":{"autoresume":true}}`
	if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.keyScreens = claudeTrustScreen(h.home), []string{claudeTrustScreenYes(h.home), "> \n"}
	})
	st = openStore(t, h)
	stop = startWatch(t, &attemptFixture{h: h, rt: rt}, "--every", "1h")
	eventually(t, func() bool {
		sup, _, err := st.LatestSupervisor(context.Background())
		return err == nil && sup.ID == 2 && sup.Status == "running"
	})
	eventually(t, func() bool { return len(rt.keysSent()) == 2 })
	stop()
	if argv := rt.lastCreate().Command; slices.Contains(argv, "--resume") {
		t.Fatalf("argv = %q, want a fresh session", argv)
	}
	if !slices.Equal(rt.keysSent(), []string{"down", "enter"}) {
		t.Fatalf("keys = %q", rt.keysSent())
	}
}

func TestARestoredSupervisorTerminalIsClosed(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	session := rt.lastCreate().Command[3]
	pid := rt.lastPID()
	rt.srv.SetGeneration("gen-2")
	stray := rt.addShell(t, h.home, "hand-supervisor")
	restored := rt.addShell(t, h.home, "")
	rt.setSession(restored, session)
	operator := rt.addShell(t, h.home, "")
	rt.setSession(operator, "0d7a5c6e-6b1f-4f4e-9a57-2b8f0c1d2e3f")
	has(t, "show", h.ok("supervisor", "show"), "status: interrupted", "reason:", "luvus server restarted")
	if !rt.isClosed(stray) || !rt.isClosed(restored) {
		t.Fatalf("restored supervisor terminals left open: labelled %v, by session %v", !rt.isClosed(stray), !rt.isClosed(restored))
	}
	if !gone(pid) {
		t.Fatalf("supervisor %d survived the restart", pid)
	}
	has(t, "resume", h.ok("supervisor", "resume"), "supervisor: s2", "status: running")
	late := rt.addShell(t, h.home, "hand-supervisor")
	lateRestored := rt.addShell(t, h.home, "")
	rt.setSession(lateRestored, session)
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s2", "status: running")
	if !rt.isClosed(late) || !rt.isClosed(lateRestored) {
		t.Fatal("a stray supervisor terminal next to the live one was left open")
	}
	h.ok("supervisor", "stop")
	startClaudeSupervisor(h)
	older := rt.addShell(t, h.home, "")
	rt.setSession(older, session)
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s3", "status: running")
	if !rt.isClosed(older) {
		t.Fatal("a restored terminal of an earlier supervisor session was left open")
	}
	if rt.isClosed(operator) {
		t.Fatal("closed the operator's own session in the fleet home")
	}
}

func TestAutoresumeSaysWhenTheSupervisorHasNoSession(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	policy := `{"supervisor":{"autoresume":true}}`
	if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	opencodeSupervisor(t, h, rt, func(int32) {})
	h.ok("supervisor", "start", "--harness", "opencode")
	st := openStore(t, h)
	if err := st.SetSupervisorSession(context.Background(), 1, ""); err != nil {
		t.Fatal(err)
	}
	rt.srv.SetGeneration("gen-2")
	stop := startWatch(t, &attemptFixture{h: h, rt: rt}, "--every", "1h")
	eventually(t, func() bool {
		sup, _, err := st.LatestSupervisor(context.Background())
		return err == nil && sup.Status == "interrupted"
	})
	time.Sleep(200 * time.Millisecond)
	out, _ := stop()
	if !strings.Contains(out, "autoresume: s1 has no known session; start a new one") {
		t.Fatalf("watch out = %q", out)
	}
	if n := len(rt.srv.Calls("terminal.backend.create")); n != 1 {
		t.Fatalf("autoresume made %d create calls", n)
	}
}

func TestAutoresumeHonoursAPendingSwitch(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	policy := `{"supervisor":{"autoresume":true}}`
	if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	startClaudeSupervisor(h)
	session := rt.lastCreate().Command[3]
	has(t, "switch", h.ok("supervisor", "switch", "--model", "opus", "--effort", "high"), "switch: pending")
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	rt.srv.SetGeneration("gen-2")
	stop := startWatch(t, &attemptFixture{h: h, rt: rt}, "--every", "1h")
	st := openStore(t, h)
	eventually(t, func() bool {
		sup, _, err := st.LatestSupervisor(context.Background())
		return err == nil && sup.ID == 2 && sup.Status == "running"
	})
	stop()
	resumedArgv(t, rt, session, "opus", "high")
}
