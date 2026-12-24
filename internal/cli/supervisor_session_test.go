package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/agydb/agytest"
	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
)

func TestOpencodeSupervisorPromptIsSubmitted(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	fakebin.Install(t, h.vars["PATH"], "opencode", "fake", map[string]string{"on session": "[]\n", "on api": "", "sleep": "300s"})
	rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.revision, rt.status, rt.afterKeys = "  ┃  You are supervisor s1 of the Hand fleet\n  "+opencodeBar+"\n", 7, "idle", "working"
	})
	has(t, "start", h.ok("supervisor", "start", "--harness", "opencode"), "supervisor: s1", "prompt: submitted")
	argv := rt.lastCreate().Command
	if len(argv) != 7 || !slices.Equal(argv[1:4], []string{"--standalone", "--auto", "--session"}) || !hasOpencodeID(argv[4]) || argv[5] != "--prompt" || !launchPrompt.MatchString(argv[6]) {
		t.Fatalf("argv = %q", argv)
	}
	has(t, "show", h.ok("supervisor", "show"), "session: "+argv[4])
	if got := rt.keysSent(); !slices.Equal(got, []string{"enter"}) {
		t.Fatalf("keys = %q", got)
	}
	has(t, "show", h.ok("supervisor", "show"), "status: running", "agent: working")
}

func TestOpencodeEnterIsRetriedWhileItsScreenLoads(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	opencodeSupervisor(t, h, rt, func(n int32) {
		if n == 2 {
			rt.set(func(rt *fakeRuntime) { rt.status = "working" })
		}
	})
	has(t, "start", h.ok("supervisor", "start", "--harness", "opencode"), "prompt: submitted")
	if got := rt.keysSent(); !slices.Equal(got, []string{"enter", "enter"}) {
		t.Fatalf("keys = %q", got)
	}
}

func TestAnAgySupervisorStartsAndAcceptsItsFleetTrust(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	has(t, "start", startAgySupervisor(t, h, rt), "harness: agy", "trust: accepted")
	argv := rt.lastCreate().Command
	want := []string{exe(h.vars["PATH"], "agy"), "--model", "gemini-3.8-flash-low", "--dangerously-skip-permissions", "-i"}
	if len(argv) != 6 || !slices.Equal(argv[:5], want) || !strings.HasPrefix(argv[5], "You are supervisor s1 of the Hand fleet ") {
		t.Fatalf("argv = %q", argv)
	}
	if !slices.Equal(rt.keysSent(), []string{"enter"}) {
		t.Fatalf("keys = %q", rt.keysSent())
	}
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.keys", "supervisor.blocked"}, 10)
	if err != nil || len(events) != 1 || events[0].Kind != "supervisor.keys" || events[0].Detail != "s1: enter" {
		t.Fatalf("events = %+v, %v", events, err)
	}
}

func TestAClaudeSupervisorStartsAndAcceptsItsFleetTrust(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.keyScreens = claudeTrustScreen(h.home), []string{claudeTrustScreenYes(h.home), "> \n"}
	})
	out := startClaudeSupervisor(h)
	has(t, "start", out, "harness: claude", "trust: accepted")
	argv := rt.lastCreate().Command
	if len(argv) != 9 || filepath.Base(argv[0]) != exe("", "claude") || !strings.HasPrefix(argv[8], "You are supervisor s1 of the Hand fleet ") {
		t.Fatalf("argv = %q", argv)
	}
	if !slices.Equal(rt.keysSent(), []string{"down", "enter"}) {
		t.Fatalf("keys = %q", rt.keysSent())
	}
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.keys", "supervisor.blocked"}, 10)
	if err != nil || len(events) != 1 || events[0].Kind != "supervisor.keys" || events[0].Detail != "s1: down enter" {
		t.Fatalf("events = %+v, %v", events, err)
	}
}

func TestAClaudeSupervisorWithCursorOnYesPressesOnlyEnter(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	rt.set(func(rt *fakeRuntime) { rt.screen, rt.afterScreen = claudeTrustScreenYes(h.home), "> \n" })
	has(t, "start", startClaudeSupervisor(h), "trust: accepted")
	if !slices.Equal(rt.keysSent(), []string{"enter"}) {
		t.Fatalf("keys = %q", rt.keysSent())
	}
}

func TestAnAgySupervisorFindsAndResumesItsConversation(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startAgySupervisor(t, h, rt)
	argv := rt.lastCreate().Command
	dir := filepath.Join(h.vars["HOME"], ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	agytest.Conversation(t, dir, "c1", h.home, 18001, 256000, agytest.Step{Type: 14, Text: argv[len(argv)-1], At: time.Now()})
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	has(t, "send", h.ok("supervisor", "send", "--text", "hello"), "delivered: yes")
	has(t, "show", h.ok("supervisor", "show"), "session: c1")
	h.ok("supervisor", "stop")
	has(t, "resume", h.ok("supervisor", "resume"), "supervisor: s2", "session: c1")
	if got := rt.lastCreate().Command; !slices.Equal(got[1:], []string{"--model", "gemini-3.8-flash-low", "--dangerously-skip-permissions", "--conversation", "c1"}) {
		t.Fatalf("resume argv = %q", got)
	}
}

func TestAnOmpSupervisorFindsAndResumesItsSession(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	has(t, "start", h.ok("supervisor", "start", "--harness", "omp", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--effort", "low"), "supervisor: s1", "harness: omp", "status: running")
	argv := rt.lastCreate().Command
	if len(argv) != 9 || !slices.Equal(argv[1:8], []string{"--auto-approve", "--no-title", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--thinking", "low", "--"}) {
		t.Fatalf("argv = %q", argv)
	}
	if m := launchPrompt.FindStringSubmatch(argv[8]); m == nil || m[1] != "s1" {
		t.Fatalf("prompt = %q", argv[8])
	}
	id := "01a1abdf-088f-707d-8973-c784c54b54eb"
	ompConversation(t, ompSessions(t, h), id, h.home, argv[len(argv)-1], time.Now())
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	has(t, "show", h.ok("supervisor", "show"), "session: "+id)
	has(t, "send", h.ok("supervisor", "send", "--text", "hello"), "delivered: yes")
	h.ok("supervisor", "stop")
	has(t, "resume", h.ok("supervisor", "resume"), "supervisor: s2", "session: "+id)
	if got := rt.lastCreate().Command; !slices.Equal(got[len(got)-2:], []string{"--resume", id}) {
		t.Fatalf("resume argv = %q", got)
	}
}

func TestAnOmpSupervisorFindsItsSessionUnderARelativeAgentDir(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	h.vars["PI_CODING_AGENT_DIR"] = ".omp-agent"
	has(t, "start", h.ok("supervisor", "start", "--harness", "omp", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--effort", "low"), "supervisor: s1", "harness: omp", "status: running")
	argv := rt.lastCreate().Command
	id := "01a1abdf-088f-707d-8973-c784c54b54ec"
	dir := filepath.Join(h.home, ".omp-agent", "sessions", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ompConversation(t, dir, id, h.home, argv[len(argv)-1], time.Now())
	has(t, "show", h.ok("supervisor", "show"), "session: "+id)
}

func TestShowNamesTheAgentDirWhenThePaneHasAnOmpSessionHandCannotFind(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	agent := filepath.Join(t.TempDir(), "agent")
	h.vars["PI_CODING_AGENT_DIR"] = agent
	has(t, "start", h.ok("supervisor", "start", "--harness", "omp", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--effort", "low"), "supervisor: s1")
	rt.setSession(rt.terms[len(rt.terms)-1].id, "01a1abdf-088f-707d-8973-c784c54b54ed")
	h.advance(3 * time.Minute)
	out := h.ok("supervisor", "show")
	has(t, "show", out, `session: ""`, "note: ", "PI_CODING_AGENT_DIR", "01a1abdf-088f-707d-8973-c784c54b54ed")
	has(t, "send", h.ok("supervisor", "send", "--text", "hello"), "delivered: no", "why: ", "PI_CODING_AGENT_DIR")
}

func TestShowNamesTheAgentDirWhenLuvusReportsNoOmpSession(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	agent := filepath.Join(t.TempDir(), "agent")
	h.vars["PI_CODING_AGENT_DIR"] = agent
	has(t, "start", h.ok("supervisor", "start", "--harness", "omp", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--effort", "low"), "supervisor: s1")
	h.advance(3 * time.Minute)
	has(t, "show", h.ok("supervisor", "show"), `session: ""`, "note: ", "sessions", "PI_CODING_AGENT_DIR", "different")
	has(t, "send", h.ok("supervisor", "send", "--text", "hello"), "delivered: no", "why: ", "sessions", "PI_CODING_AGENT_DIR")
}

func TestTheWatcherNamesTheOmpAgentDirOnceAndResetsWhenTheSessionArrives(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	agent := filepath.Join(t.TempDir(), "agent")
	h.vars["PI_CODING_AGENT_DIR"] = agent
	has(t, "start", h.ok("supervisor", "start", "--harness", "omp", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--effort", "low"), "supervisor: s1")
	h.advance(3 * time.Minute)
	fx := &attemptFixture{h: h, rt: rt}
	stop := startWatch(t, fx)
	pane := rt.terms[len(rt.terms)-1].pane
	explains := func() int { return len(rt.srv.Calls("agent.explain")) }
	publish := func() {
		before := explains()
		rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": pane, "status": "working", "agent": "omp"})
		eventually(t, func() bool { return explains() > before })
	}
	publish()
	publish()
	id := "01a1abdf-088f-707d-8973-c784c54b54ef"
	dir := filepath.Join(agent, "sessions", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := ompConversation(t, dir, id, h.home, rt.lastCreate().Command[len(rt.lastCreate().Command)-1], h.clock())
	publish()
	st := openStore(t, h)
	if err := st.SetSupervisorSession(context.Background(), 1, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	publish()
	out, code := stop()
	if code != 0 {
		t.Fatalf("watch exit = %d, out %q", code, out)
	}
	if n := strings.Count(out, "omp session mismatch: "); n != 2 {
		t.Fatalf("mismatch notes = %d, out %q", n, out)
	}
}

func TestAgyDiscoveryIgnoresAnotherFleetsConversation(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startAgySupervisor(t, h, rt)
	argv := rt.lastCreate().Command
	prompt := argv[len(argv)-1]
	dir := agyConversations(t, h)
	agytest.Conversation(t, dir, "mine", "", 0, 0, agytest.Step{Type: 14, Text: prompt, At: time.Now()})
	other := strings.Replace(prompt, "of the Hand fleet ", "of the Hand fleet other-", 1)
	theirs := agytest.Conversation(t, dir, "theirs", "", 0, 0, agytest.Step{Type: 14, Text: other, At: time.Now()})
	if err := os.Chtimes(theirs, time.Now().Add(time.Minute), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	h.ok("supervisor", "send", "--text", "hello")
	has(t, "show", h.ok("supervisor", "show"), "session: mine")
}

func TestAnAgyStartWithoutATrustScreenDoesNotWait(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	setWait(t, cli.TrustWait, 10*time.Second)
	rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	began := time.Now()
	has(t, "start", h.ok("supervisor", "start", "--harness", "agy", "--model", "gemini-3.8-flash-low"), "trust: not asked")
	if took := time.Since(began); took > 3*time.Second {
		t.Fatalf("start waited %s for a trust screen that never came", took)
	}
}

func TestOpencodeSupervisorThatNeverSubmitsRecordsABlockedNote(t *testing.T) {
	setWait(t, cli.PrefillWait, 600*time.Millisecond)
	h, rt := newSupervisorFixture(t)
	opencodeSupervisor(t, h, rt, func(int32) {})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.onRead = "", func() { time.AfterFunc(time.Minute, cancel) }
	})
	out, errOut, code := h.runCtx(ctx, "supervisor", "start", "--harness", "opencode")
	if ctx.Err() != nil || code != 0 || !strings.Contains(out, "prompt: not submitted") {
		t.Fatalf("ended by the test=%v code=%d out=%q stderr=%q", ctx.Err() != nil, code, out, errOut)
	}
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.blocked"}, 10)
	if err != nil || len(events) != 1 || events[0].Detail != "s1: launch prompt not submitted; press Enter" {
		t.Fatalf("events = %+v, %v", events, err)
	}
}

func TestOpencodeSupervisorResumesItsChosenSession(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	opencodeSupervisor(t, h, rt, func(int32) {})
	h.ok("supervisor", "start", "--harness", "opencode")
	session := rt.lastCreate().Command[4]
	h.ok("supervisor", "stop")
	has(t, "resume", h.ok("supervisor", "resume"), "supervisor: s2", "session: "+session)
	if argv := rt.lastCreate().Command; !slices.Equal(argv[1:], []string{"--standalone", "--auto", "--session", session}) {
		t.Fatalf("argv = %q", argv)
	}
}

func TestOpencodeSupervisorFromAnOlderHandResumesByItsStoredSession(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	opencodeSupervisor(t, h, rt, func(int32) {})
	h.ok("supervisor", "start", "--harness", "opencode")
	h.ok("supervisor", "stop")
	const older = "ses_2b1c9f00affeXYZabc123456"
	if err := openStore(t, h).SetSupervisorSession(context.Background(), 1, older); err != nil {
		t.Fatal(err)
	}
	has(t, "resume", h.ok("supervisor", "resume"), "supervisor: s2", "session: "+older)
	if argv := rt.lastCreate().Command; !slices.Equal(argv[1:], []string{"--standalone", "--auto", "--session", older}) {
		t.Fatalf("argv = %q", argv)
	}
}

func TestOpencodeSupervisorWithNoStoredSessionIsNotResumed(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	opencodeSupervisor(t, h, rt, func(int32) {})
	h.ok("supervisor", "start", "--harness", "opencode")
	h.ok("supervisor", "stop")
	if err := openStore(t, h).SetSupervisorSession(context.Background(), 1, ""); err != nil {
		t.Fatal(err)
	}
	creates := len(rt.srv.Calls("terminal.backend.create"))
	_, errOut, code := h.run("supervisor", "resume")
	if code != 3 || !strings.Contains(errOut, "supervisor s1 has no known session to resume") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if n := len(rt.srv.Calls("terminal.backend.create")); n != creates {
		t.Fatalf("resume made %d create calls", n-creates)
	}
}

func TestOpencodeSupervisorLaunchedWithoutAStoredSessionStillGetsMessages(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	opencodeSupervisor(t, h, rt, func(int32) {})
	h.ok("supervisor", "start", "--harness", "opencode")
	if err := openStore(t, h).SetSupervisorSession(context.Background(), 1, ""); err != nil {
		t.Fatal(err)
	}
	has(t, "send", h.ok("supervisor", "send", "--text", "hello"), "delivered: yes")
}
