package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/agydb/agytest"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
)

func TestSwitchWhileIdleRelaunchesTheSession(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	session := rt.lastCreate().Command[3]
	cursor := regexp.MustCompile(`wake_cursor: [0-9]+`).FindString(h.ok("supervisor", "show"))
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	has(t, "switch", h.ok("supervisor", "switch", "--model", "opus", "--effort", "high"), "supervisor: s2", "switch: applied", "model: opus", "effort: high")
	resumedArgv(t, rt, session, "opus", "high")
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s2", "resumes: s1", "harness: claude opus high", "status: running", cursor)
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.stopped"}, 10)
	if err != nil || len(events) != 1 || !strings.HasPrefix(events[0].Detail, "s1: switched to opus high") {
		t.Fatalf("stop events = %+v, %v", events, err)
	}
}

func TestSwitchAndResumeReadAServedModelId(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	session := rt.lastCreate().Command[3]
	if err := openStore(t, h).SetSupervisorModel(context.Background(), 1, "claude-sonnet-5-5", "low"); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("supervisor", "switch", "--model", "sonnet", "--effort", "low"); code != 3 || !strings.Contains(errOut, "already runs claude-sonnet-5-5 low") {
		t.Fatalf("switch to the alias of the running id code=%d stderr=%q", code, errOut)
	}
	h.ok("supervisor", "stop")
	h.ok("supervisor", "resume")
	resumedArgv(t, rt, session, "claude-sonnet-5-5", "low")
}

func TestSwitchWhileWorkingWaitsForTheTurn(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	fx := &attemptFixture{h: h, rt: rt}
	pane := supervisorPane(t, startClaudeSupervisor(h))
	session := rt.lastCreate().Command[3]
	why := "why: switching to opus high after this turn"
	has(t, "switch", h.ok("supervisor", "switch", "--model", "opus", "--effort", "high"), "supervisor: s1", "switch: pending", why, "hand supervisor switch --cancel")
	has(t, "send one", h.ok("supervisor", "send", "--text", "one"), "delivered: no", why)
	has(t, "send two", h.ok("supervisor", "send", "--text", "two"), "delivered: no", why)
	if got := rt.prompts(); len(got) != 0 {
		t.Fatalf("delivered while a switch waits: %q", got)
	}
	stop := startWatch(t, fx, "--every", "1h")
	publishStatus(fx, pane, "idle")
	eventually(t, func() bool {
		return slices.Equal(rt.prompts(), []string{"[hand v1 resume] you are now s2 (resumes s1)", "one", "two"})
	})
	stop()
	resumedArgv(t, rt, session, "opus", "high")
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s2", "pending: 0")
}

func TestSwitchCanBeCanceled(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	h.ok("supervisor", "switch", "--model", "opus", "--effort", "high")
	has(t, "show", h.ok("supervisor", "show"), "switch: opus high")
	has(t, "cancel", h.ok("supervisor", "switch", "--cancel"), "supervisor: s1", "switch: canceled")
	if out := h.ok("supervisor", "show"); strings.Contains(out, "switch:") {
		t.Fatalf("show after cancel = %q", out)
	}
	if _, _, code := h.run("supervisor", "switch", "--cancel"); code != 3 {
		t.Fatalf("second cancel code = %d", code)
	}
}

func TestSwitchRefusals(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	if _, _, code := h.run("supervisor", "switch", "--model", "opus"); code != 3 {
		t.Fatalf("no supervisor code = %d", code)
	}
	startClaudeSupervisor(h)
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 2, "switch"},
		{[]string{"--profile", "deep", "--model", "opus"}, 2, "-profile"},
		{[]string{"--model", "a b"}, 2, "claude model"},
		{[]string{"--model", "sonnet", "--effort", "low"}, 3, "already"},
		{[]string{"--effort", "very high"}, 2, "effort"},
	} {
		_, errOut, code := h.run(append([]string{"supervisor", "switch"}, c.args...)...)
		if code != c.code || !strings.Contains(errOut, c.want) {
			t.Fatalf("switch %q: code=%d stderr=%q", c.args, code, errOut)
		}
	}
	has(t, "switch", h.ok("supervisor", "switch", "--model", "opus", "--effort", "xhigh"), "switch: pending", "model: opus")
	if _, errOut, code := h.run("supervisor", "switch", "--effort", "max"); code != 3 || !strings.Contains(errOut, "--cancel") {
		t.Fatalf("second switch code=%d stderr=%q", code, errOut)
	}
}

func TestResumeHonoursAPendingSwitch(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	session := rt.lastCreate().Command[3]
	has(t, "switch", h.ok("supervisor", "switch", "--model", "opus", "--effort", "high"), "switch: pending")
	h.ok("supervisor", "stop")
	has(t, "resume", h.ok("supervisor", "resume"), "supervisor: s2")
	resumedArgv(t, rt, session, "opus", "high")
}

func TestSwitchWithOnlyEffortKeepsTheModel(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	session := rt.lastCreate().Command[3]
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	has(t, "switch", h.ok("supervisor", "switch", "--effort", "high"), "switch: applied", "model: sonnet", "effort: high")
	resumedArgv(t, rt, session, "sonnet", "high")
}

func TestCancelDuringAnApplyWaitsForIt(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	has(t, "switch", h.ok("supervisor", "switch", "--model", "opus", "--effort", "high"), "switch: pending")
	rt.set(func(rt *fakeRuntime) { rt.status, rt.closeDelay = "idle", 1500*time.Millisecond })
	done := make(chan int, 1)
	go func() {
		_, _, code := h.run("supervisor", "send", "--text", "hello")
		done <- code
	}()
	time.Sleep(700 * time.Millisecond)
	if _, errOut, code := h.run("supervisor", "switch", "--cancel"); code != 3 || !strings.Contains(errOut, "no pending switch") {
		t.Fatalf("cancel during the apply code=%d stderr=%q", code, errOut)
	}
	if code := <-done; code != 0 {
		t.Fatalf("send during the apply code = %d", code)
	}
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s2", "harness: claude opus high", "status: running", "pending: 0")
}

func TestAFailedRelaunchSaysHowToRecover(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	rt.srv.Handle("terminal.backend.create", func(json.RawMessage) (any, error) {
		return nil, fakeuhp.Fail{Code: "spawn_failed", Message: "no pty"}
	})
	_, errOut, code := h.run("supervisor", "switch", "--model", "opus", "--effort", "high")
	if code == 0 || !strings.Contains(errOut, "hand supervisor resume") {
		t.Fatalf("failed relaunch code=%d stderr=%q", code, errOut)
	}
}

func TestAnUnknownRelaunchDoesNotPromiseResume(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	rt.srv.Handle("terminal.backend.create", func(json.RawMessage) (any, error) { return nil, fakeuhp.Drop })
	_, errOut, code := h.run("supervisor", "switch", "--model", "opus", "--effort", "high")
	if code == 0 || !strings.Contains(errOut, "stays launching") || strings.Contains(errOut, "hand supervisor resume") {
		t.Fatalf("unknown relaunch code=%d stderr=%q", code, errOut)
	}
}

func TestSwitchToAnotherHarnessStartsTheNextSupervisor(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	codexCache(t, h)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	has(t, "switch", h.ok("supervisor", "switch", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low"), "supervisor: s2", "harness: codex")
	show := h.ok("supervisor", "show")
	has(t, "show", show, "supervisor: s2", "harness: codex gpt-6-luna low")
	argv := rt.lastCreate().Command
	if prompt := argv[len(argv)-1]; !strings.Contains(prompt, "You replace s1, which ran on claude;") {
		t.Fatalf("launch message = %q", prompt)
	}
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.stopped"}, 10)
	if err != nil || len(events) != 1 || !strings.HasPrefix(events[0].Detail, "s1: switched to codex") {
		t.Fatalf("stop events = %+v, %v", events, err)
	}
}

func TestSwitchingHarnessIsRefusedWhileWorking(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	codexCache(t, h)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	if _, errOut, code := h.run("supervisor", "switch", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low"); code != 3 || !strings.Contains(errOut, "s1 is working; switch harness when its turn ends, or interrupt it first") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s1", "status: running")
}

func TestSwitchingHarnessKeepsTheSupervisorWhenItCannotStartTheNext(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	codexCache(t, h)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	if err := os.Remove(exe(h.vars["PATH"], "codex")); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("supervisor", "switch", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low"); code == 0 || !strings.Contains(errOut, "codex") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s1", "status: running")
	rt.set(func(rt *fakeRuntime) { rt.status = "blocked" })
	if _, errOut, code := h.run("supervisor", "switch", "--harness", "opencode"); code != 3 || !strings.Contains(errOut, "s1 is blocked") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s1", "status: running")
}

func TestAFailedSwitchLeavesTheStoppedSupervisorToResume(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	codexCache(t, h)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	codex := exe(h.vars["PATH"], "codex")
	if err := os.Remove(codex); err != nil {
		t.Fatal(err)
	}
	if err := fakebin.WriteExecutable(codex, []byte("#!/nonexistent/sh\n")); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("supervisor", "switch", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low"); code == 0 || !strings.Contains(errOut, "s1 stopped, continue it with") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	has(t, "resume", h.ok("supervisor", "resume"), "supervisor: s3", "harness: claude")
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s3", "resumes: s1")
}

func TestSwitchingToOmpStartsTheNextSupervisor(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "idle", "" })
	has(t, "to omp", h.ok("supervisor", "switch", "--harness", "omp", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--effort", "low"), "supervisor: s2", "harness: omp")
	argv := rt.lastCreate().Command
	if !slices.Equal(argv[1:7], []string{"--auto-approve", "--no-title", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--thinking", "low"}) || !strings.Contains(argv[len(argv)-1], "You replace s1, which ran on claude;") {
		t.Fatalf("omp argv = %q", argv)
	}
}

func TestSwitchingFromAgyToClaudeAndBack(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startAgySupervisor(t, h, rt)
	dir := agyConversations(t, h)
	first := rt.lastCreate().Command
	agytest.Conversation(t, dir, "c1", h.home, 0, 0, agytest.Step{Type: 14, Text: first[len(first)-1], At: time.Now()})
	rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "idle", "" })
	h.ok("supervisor", "send", "--text", "hello")
	has(t, "s1", h.ok("supervisor", "show"), "session: c1")
	has(t, "to claude", h.ok("supervisor", "switch", "--harness", "claude", "--model", "sonnet", "--effort", "low"), "supervisor: s2", "harness: claude")
	if argv := rt.lastCreate().Command; !slices.Contains(argv, "--session-id") || !strings.Contains(argv[len(argv)-1], "You replace s1, which ran on agy;") {
		t.Fatalf("claude argv = %q", argv)
	}
	has(t, "back to agy", h.ok("supervisor", "switch", "--harness", "agy", "--model", "gemini-3.8-flash-low"), "supervisor: s3", "harness: agy", "trust: not asked")
	third := rt.lastCreate().Command
	if !slices.Contains(third, "-i") || !strings.Contains(third[len(third)-1], "You replace s2, which ran on claude;") {
		t.Fatalf("agy argv = %q", third)
	}
	later := agytest.Conversation(t, dir, "c3", h.home, 0, 0, agytest.Step{Type: 14, Text: third[len(third)-1], At: time.Now()})
	if err := os.Chtimes(later, time.Now().Add(time.Second), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	h.ok("supervisor", "send", "--text", "again")
	has(t, "s3", h.ok("supervisor", "show"), "supervisor: s3", "session: c3")
	h.ok("supervisor", "stop")
	h.ok("supervisor", "resume")
	if got := rt.lastCreate().Command; !slices.Equal(got[len(got)-2:], []string{"--conversation", "c3"}) {
		t.Fatalf("resume argv = %q", got)
	}
}

func TestStoppingKeepsAnUndiscoveredSession(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startAgySupervisor(t, h, rt)
	argv := rt.lastCreate().Command
	agytest.Conversation(t, agyConversations(t, h), "c1", h.home, 0, 0, agytest.Step{Type: 14, Text: argv[len(argv)-1], At: time.Now()})
	h.ok("supervisor", "stop")
	if got := firstSession(t, h); got != "c1" {
		t.Fatalf("s1 session = %q, want c1", got)
	}
}

func TestSwitchingHarnessKeepsAnUndiscoveredSession(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startAgySupervisor(t, h, rt)
	argv := rt.lastCreate().Command
	agytest.Conversation(t, agyConversations(t, h), "c1", h.home, 0, 0, agytest.Step{Type: 14, Text: argv[len(argv)-1], At: time.Now()})
	rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "idle", "" })
	h.ok("supervisor", "switch", "--harness", "claude", "--model", "sonnet", "--effort", "low")
	if got := firstSession(t, h); got != "c1" {
		t.Fatalf("s1 session = %q, want c1", got)
	}
}

func TestSwitchingHarnessSaysWhenTheOldTerminalWillNotClose(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	codexCache(t, h)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status, rt.closeFail = "idle", "backend_error" })
	out, errOut, code := h.run("supervisor", "switch", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low")
	if code != 0 || !strings.Contains(out, "supervisor: s2") || !strings.Contains(errOut, "did not close") {
		t.Fatalf("switch: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}
