package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/proc"
)

type createCall struct {
	CWD     string   `json:"cwd"`
	Label   string   `json:"label"`
	Command []string `json:"command"`
}

type fakeTerm struct {
	id, pane, cwd, label string
	cmd                  *exec.Cmd
	marker               string
	done                 chan struct{}
	closed               bool
}

type fakeRuntime struct {
	srv          *fakeuhp.Server
	mu           sync.Mutex
	terms        []*fakeTerm
	creates      []createCall
	env          []string
	status       string
	paneStatus   map[string]string
	hint         string
	ready        bool
	revision     int64
	revisions    []int64
	keyRevs      []int64
	marker       string
	runsIn       string
	sent         []string
	keyed        []string
	screen       string
	screens      []string
	afterScreen  string
	keyScreens   []string
	afterStall   time.Duration
	stall        time.Duration
	readFail     string
	readFailed   int
	keysFail     string
	keysFailOnce string
	keysEntered  chan struct{}
	keysGate     chan struct{}
	afterKeys    string
	explainFail  string
	onPrompt     func()
	onRead       func()
	closeFail    string
	closeDelay   time.Duration
	closeLeaves  bool
	sessions     map[string]string
	blankPane    bool
	validations  int
	validateFail bool
	needScan     bool
	scans        int
	explains     int
	createFail   string
	createFails  int
	onCreate     func(createCall)
	onClose      func()
	promptFail   string
	promptFails  int
}

func startRuntime(t *testing.T, socket string) *fakeRuntime {
	t.Helper()
	t.TempDir()
	rt := &fakeRuntime{srv: fakeuhp.Start(t, socket), status: "working", ready: true}
	rt.srv.Handle("terminal.backend.create", rt.create)
	rt.srv.Handle("terminal.backend.validate", rt.validate)
	rt.srv.Handle("terminal.backend.close", rt.close)
	rt.srv.Handle("terminal.backend.inventory", rt.inventory)
	rt.srv.Handle("agent.explain", rt.explain)
	rt.srv.Handle("agent.prompt", rt.prompt)
	rt.srv.Handle("agent.read", rt.read)
	rt.srv.Handle("agent.keys", rt.keys)
	rt.srv.Handle("terminal.backend.processes", rt.processes)
	t.Cleanup(rt.exitAll)
	return rt
}

func environment(base []string, overrides ...string) []string {
	names := make(map[string]bool, len(overrides))
	for _, kv := range overrides {
		name, _, _ := strings.Cut(kv, "=")
		names[name] = true
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		if name, _, ok := strings.Cut(kv, "="); ok && names[name] {
			continue
		}
		out = append(out, kv)
	}
	return append(out, overrides...)
}

func (rt *fakeRuntime) spawn(cwd, label string, argv []string) (*fakeTerm, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = cwd
	rt.mu.Lock()
	if rt.runsIn != "" {
		cmd.Dir = rt.runsIn
	}
	cmd.Env = environment(os.Environ(), append([]string{"HAND_TEST_AS_HAND=1"}, rt.env...)...)
	rt.mu.Unlock()
	proc.NewGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	marker, err := luvus.ProcStartMarker(cmd.Process.Pid)
	if err != nil {
		return nil, err
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.marker != "" {
		marker = rt.marker
	}
	term := &fakeTerm{id: "term-" + strconv.Itoa(len(rt.terms)+1), pane: strconv.Itoa(len(rt.terms) + 2), cwd: cwd, label: label, cmd: cmd, marker: marker, done: make(chan struct{})}
	rt.terms = append(rt.terms, term)
	go func() { _ = cmd.Wait(); close(term.done) }()
	return term, nil
}

func (rt *fakeRuntime) wire(term *fakeTerm) map[string]any {
	pane := term.pane
	if rt.blankPane {
		pane = ""
	}
	return map[string]any{
		"server_generation": rt.srv.Generation(),
		"terminal_id":       term.id,
		"pane_id":           pane,
		"cwd":               term.cwd,
		"label":             term.label,
		"root_process":      map[string]any{"pid": term.cmd.Process.Pid, "start_marker": term.marker},
	}
}

func exited(term *fakeTerm) bool {
	select {
	case <-term.done:
		return true
	default:
		return false
	}
}

func (rt *fakeRuntime) create(params json.RawMessage) (any, error) {
	var call createCall
	if err := json.Unmarshal(params, &call); err != nil {
		return nil, err
	}
	rt.mu.Lock()
	hook := rt.onCreate
	refused := ""
	if rt.createFails > 0 {
		rt.createFails--
		refused = rt.createFail
	}
	rt.mu.Unlock()
	if refused == "drop" {
		return nil, fakeuhp.Drop
	}
	if refused != "" {
		return nil, fakeuhp.Fail{Code: refused, Message: "create refused"}
	}
	if hook != nil {
		hook(call)
	}
	term, err := rt.spawn(call.CWD, call.Label, call.Command)
	if err != nil {
		return nil, fakeuhp.Fail{Code: "create_failed", Message: err.Error()}
	}
	rt.mu.Lock()
	rt.creates = append(rt.creates, call)
	rt.mu.Unlock()
	return rt.wire(term), nil
}

func (rt *fakeRuntime) locate(params json.RawMessage) (*fakeTerm, error) {
	var loc struct {
		ServerGeneration string `json:"server_generation"`
		TerminalID       string `json:"terminal_id"`
	}
	if err := json.Unmarshal(params, &loc); err != nil {
		return nil, err
	}
	if loc.ServerGeneration != rt.srv.Generation() {
		return nil, fakeuhp.Fail{Code: "stale_server", Message: "server generation changed"}
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, term := range rt.terms {
		if term.id == loc.TerminalID && !term.closed {
			return term, nil
		}
	}
	return nil, fakeuhp.Fail{Code: "stale_terminal", Message: "terminal is gone"}
}

func (rt *fakeRuntime) validate(params json.RawMessage) (any, error) {
	rt.mu.Lock()
	rt.validations++
	fail := rt.validateFail
	rt.mu.Unlock()
	if fail {
		return nil, fakeuhp.Drop
	}
	term, err := rt.locate(params)
	if err != nil {
		return nil, err
	}
	if exited(term) {
		return map[string]any{"state": "gone"}, nil
	}
	return map[string]any{"state": "alive"}, nil
}

func (rt *fakeRuntime) close(params json.RawMessage) (any, error) {
	term, err := rt.locate(params)
	if err != nil {
		return nil, err
	}
	rt.mu.Lock()
	gone, leaves := term.done, rt.closeLeaves
	rt.mu.Unlock()
	if leaves {
		gone = make(chan struct{})
		close(gone)
	} else if !exited(term) {
		killGroup(term.cmd)
	}
	select {
	case <-gone:
	case <-time.After(workerReap):
		return nil, fakeuhp.Fail{Code: "close_timeout", Message: "the terminal tree did not exit within " + workerReap.String() + "; root process " + strconv.Itoa(term.cmd.Process.Pid) + " survived"}
	}
	rt.mu.Lock()
	hook := rt.onClose
	rt.mu.Unlock()
	if hook != nil {
		hook()
	}
	rt.mu.Lock()
	fail := rt.closeFail
	if fail == "" {
		term.closed = true
	}
	delay := rt.closeDelay
	rt.mu.Unlock()
	if fail != "" {
		return nil, fakeuhp.Fail{Code: fail, Message: "the backend could not close the terminal"}
	}
	rt.srv.Publish("pane.closed", map[string]any{"pane": term.pane})
	time.Sleep(delay)
	return map[string]any{"state": "succeeded"}, nil
}

func (rt *fakeRuntime) inventory(json.RawMessage) (any, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	terms := []any{}
	for _, term := range rt.terms {
		if !term.closed && !exited(term) {
			terms = append(terms, rt.wire(term))
		}
	}
	return map[string]any{"server_generation": rt.srv.Generation(), "terminals": terms}, nil
}

func (rt *fakeRuntime) explain(params json.RawMessage) (any, error) {
	var p struct {
		Pane string `json:"pane"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.explains++
	if rt.explainFail != "" {
		return nil, fakeuhp.Fail{Code: rt.explainFail, Message: "explain failed"}
	}
	status := rt.status
	if s, ok := rt.paneStatus[p.Pane]; ok {
		status = s
	}
	out := map[string]any{"pane": p.Pane, "agent": "claude", "status": status, "state_evidence": map[string]any{"blocked_hint": rt.hint}}
	if id, ok := rt.sessions[p.Pane]; ok {
		out["session"] = map[string]any{"agent": "claude", "id": id}
	}
	return out, nil
}

func (rt *fakeRuntime) setSession(terminalID, session string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.sessions == nil {
		rt.sessions = map[string]string{}
	}
	for _, term := range rt.terms {
		if term.id == terminalID {
			rt.sessions[term.pane] = session
		}
	}
}

func (rt *fakeRuntime) prompt(params json.RawMessage) (any, error) {
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.promptFails > 0 {
		rt.promptFails--
		return nil, fakeuhp.Fail{Code: rt.promptFail, Message: "prompt failed"}
	}
	if !rt.ready || rt.needScan {
		return nil, fakeuhp.Fail{Code: "agent_not_ready", Message: "no prompt input was queued"}
	}
	rt.sent = append(rt.sent, p.Text)
	if rt.onPrompt != nil {
		rt.onPrompt()
	}
	return map[string]any{"submitted": true}, nil
}

func (rt *fakeRuntime) read(json.RawMessage) (any, error) {
	rt.mu.Lock()
	stall := rt.stall
	rt.mu.Unlock()
	time.Sleep(stall)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.readFail != "" {
		rt.readFailed++
		return nil, fakeuhp.Fail{Code: rt.readFail, Message: "terminal is gone"}
	}
	if hook := rt.onRead; hook != nil {
		rt.onRead = nil
		hook()
	}
	text := "Do you want to proceed?\n❯ 1. Yes"
	if rt.screen != "" {
		text = rt.screen
	}
	if len(rt.screens) > 0 {
		text, rt.screens = rt.screens[0], rt.screens[1:]
	}
	if len(rt.revisions) > 0 {
		rt.revision, rt.revisions = rt.revisions[0], rt.revisions[1:]
	}
	return map[string]any{"text": text, "content_revision": rt.revision, "terminal_id": rt.terms[len(rt.terms)-1].id}, nil
}

func (rt *fakeRuntime) keys(params json.RawMessage) (any, error) {
	var p struct {
		Keys     []string `json:"keys"`
		Revision int64    `json:"if_content_revision"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	rt.mu.Lock()
	if rt.keysEntered != nil {
		close(rt.keysEntered)
		rt.keysEntered = nil
	}
	gate := rt.keysGate
	rt.keysGate = nil
	rt.mu.Unlock()
	if gate != nil {
		<-gate
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.keysFail != "" {
		return nil, fakeuhp.Fail{Code: rt.keysFail, Message: "keys failed"}
	}
	if rt.keysFailOnce != "" {
		code := rt.keysFailOnce
		rt.keysFailOnce = ""
		return nil, fakeuhp.Fail{Code: code, Message: "keys failed"}
	}
	if rt.needScan {
		return nil, fakeuhp.Fail{Code: "agent_not_ready", Message: "target pane is not a running agent"}
	}
	if p.Revision != rt.revision {
		return nil, fakeuhp.Fail{Code: "content_revision_conflict", Message: "expected content_revision=" + strconv.FormatInt(p.Revision, 10)}
	}
	rt.keyed = append(rt.keyed, p.Keys...)
	rt.keyRevs = append(rt.keyRevs, p.Revision)
	if rt.afterKeys != "" {
		rt.status = rt.afterKeys
	}
	if rt.afterScreen != "" {
		rt.screen = rt.afterScreen
	}
	if len(rt.keyScreens) > 0 {
		rt.screen, rt.keyScreens = rt.keyScreens[0], rt.keyScreens[1:]
	}
	rt.stall = rt.afterStall
	return map[string]any{"type": "ok"}, nil
}

func (rt *fakeRuntime) processes(json.RawMessage) (any, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.scans++
	rt.needScan = false
	return map[string]any{"scan": "observed", "executables": []string{"claude"}}, nil
}

func (rt *fakeRuntime) set(fn func(*fakeRuntime)) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	fn(rt)
}

func harnessArgv(argv []string) []string {
	if len(argv) > 5 && argv[1] == "attempt" && argv[2] == "_exec" {
		if i := slices.Index(argv, "--"); i >= 0 {
			return argv[i+1:]
		}
	}
	return argv
}

func (rt *fakeRuntime) lastCreate() createCall {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	call := rt.creates[len(rt.creates)-1]
	call.Command = harnessArgv(call.Command)
	return call
}

func (rt *fakeRuntime) lastSent() createCall {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.creates[len(rt.creates)-1]
}

func (rt *fakeRuntime) lastPID() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.terms[len(rt.terms)-1].cmd.Process.Pid
}

func (rt *fakeRuntime) prompts() []string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return slices.Clone(rt.sent)
}

func (rt *fakeRuntime) keysSent() []string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return slices.Clone(rt.keyed)
}

func (rt *fakeRuntime) keyRevisions() []int64 {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return slices.Clone(rt.keyRevs)
}

func (rt *fakeRuntime) exitAll() {
	rt.mu.Lock()
	terms := slices.Clone(rt.terms)
	rt.mu.Unlock()
	for _, term := range terms {
		if !exited(term) {
			killGroup(term.cmd)
		}
		select {
		case <-term.done:
		case <-time.After(workerReap):
		}
	}
}

func (rt *fakeRuntime) addShell(t *testing.T, cwd, label string) string {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	term, err := rt.spawn(cwd, label, []string{sleep, "300"})
	if err != nil {
		t.Fatal(err)
	}
	return term.id
}

func (rt *fakeRuntime) isClosed(id string) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, term := range rt.terms {
		if term.id == id {
			return term.closed
		}
	}
	return false
}

func TestACloseThatOutlivesTheReapFailsOpen(t *testing.T) {
	reap := workerReap
	workerReap = 50 * time.Millisecond
	t.Cleanup(func() { workerReap = reap })

	rt := startRuntime(t, fakeuhp.ShortSocket(t))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = environment(os.Environ(), "HAND_TEST_AS_HAND=", "HAND_TEST_HOLD=")
	proc.NewGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("root process: %v", err)
	}
	term := &fakeTerm{id: "term-1", pane: "2", cmd: cmd, done: make(chan struct{})}
	rt.mu.Lock()
	rt.terms = append(rt.terms, term)
	rt.mu.Unlock()

	stream, err := luvus.Client{Socket: rt.srv.Socket}.Subscribe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	eventually(t, func() bool { return rt.srv.Subscribers() == 1 })

	params, err := json.Marshal(map[string]any{"server_generation": rt.srv.Generation(), "terminal_id": term.id})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := rt.close(params)
	var fail fakeuhp.Fail
	if !errors.As(err, &fail) || fail.Code != "close_timeout" {
		t.Fatalf("close = %v, %v; want a close_timeout failure", answer, err)
	}
	if pid := strconv.Itoa(cmd.Process.Pid); !strings.Contains(fail.Message, pid) {
		t.Fatalf("close_timeout does not name the root process %d: %q", cmd.Process.Pid, fail.Message)
	}
	if answer != nil {
		t.Fatalf("a timed-out close answered %v", answer)
	}
	if rt.isClosed(term.id) {
		t.Fatal("a timed-out close marked the terminal closed")
	}

	rt.srv.Publish("test.sentinel", map[string]any{})
	ev, err := stream.Next()
	if err != nil || ev.Event != "test.sentinel" {
		t.Fatalf("first event after the timeout = %+v, %v; want the sentinel and no pane.closed", ev, err)
	}
}

type attemptFixture struct {
	h     *harness
	rt    *fakeRuntime
	repo  string
	brief string

	watchExited chan struct{}
	watchExit   string
	watchStderr string
}

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "maintenance.autoDetach", "false"},
		{"config", "gc.autoDetach", "false"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "root"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v: %s", args, err, out)
		}
	}
	origin := filepath.Join(t.TempDir(), "origin.git")
	for _, args := range [][]string{
		{"clone", "-q", "--bare", dir, origin},
		{"-C", dir, "remote", "add", "origin", origin},
		{"-C", dir, "fetch", "-q", "origin"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v: %s", args, err, out)
		}
	}
	return dir
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func fakeBin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	withPids := func(m map[string]string) map[string]string {
		m["pidout"], m["argv"] = filepath.Join(dir, "pids"), filepath.Join(dir, "argv")
		return m
	}
	for name, listing := range map[string]string{"claude": "on -p", "codex": "on debug", "opencode": "on models"} {
		params := map[string]string{"on --version": "fake 1.0\n", listing: "", "on api": "", "on auth": "", "on login": "", "sleep": "300s"}
		if name == "codex" {
			params["codexmcp"] = "1"
		}
		fakebin.Install(t, dir, name, "fake", withPids(params))
	}
	fakebin.Install(t, dir, "agy", "fake", withPids(map[string]string{"on --version": "fake 1.0\n", "on models": "gemini-3.8-flash-low\tGemini 3.8 Flash (Low)\n", "sleep": "300s"}))
	fakebin.Install(t, dir, "copilot", "fake", withPids(map[string]string{"on --version": "fake 1.0\n", "on help": copilotHelp, "sleep": "300s"}))
	fakebin.Install(t, dir, "omp", "fake", withPids(map[string]string{"on --version": "omp/18.16.0\n", "on models": ompModels, "sleep": "300s"}))
	fakebin.Install(t, dir, "command-code", "fake", withPids(map[string]string{"on --version": "1.93.0\n", "on --list-models": commandCodeList, "sleep": "300s"}))
	return dir
}

func newAttemptFixture(t *testing.T) *attemptFixture {
	t.Helper()
	return newAttemptFixtureAt(t, t.TempDir())
}

func newAttemptFixtureAt(t *testing.T, home string) *attemptFixture {
	t.Helper()
	bin := fakeBin(t)
	fx := &attemptFixture{h: newHarness(t)}
	fx.h.home = home
	t.Cleanup(func() {
		pids := filepath.Join(bin, "pids")
		keepersGone(t, bin, pids)
		workersGone(t, pids)
		worktreesGone(t, pids, filepath.Join(fx.h.vars["SECONDHAND_HOME"], "worktrees"))
	})
	fx.repo = gitRepo(t)
	fx.rt = startRuntime(t, fakeuhp.ShortSocket(t))
	fx.rt.env = []string{"SECONDHAND_HOME=" + fx.h.vars["SECONDHAND_HOME"]}
	fx.h.vars["HAND_LUVUS_SOCKET"] = fx.rt.srv.Socket
	fx.h.vars["PATH"] = bin
	fx.h.vars["HOME"] = t.TempDir()
	fx.brief = filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(fx.brief, []byte("Fix the login bug, commit, then stop."), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("init")
	fx.h.ok("project", "add", "app", fx.repo)
	fx.h.ok("task", "add", "app", "Fix login")
	fx.h.ok("task", "start", "t1")
	return fx
}

var workerReap = 5 * time.Second

type recordedWorker struct {
	pid    int
	marker string
}

func recordedWorkers(pids string) []recordedWorker {
	b, err := os.ReadFile(pids)
	if err != nil {
		return nil
	}
	var out []recordedWorker
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		out = append(out, recordedWorker{pid: pid, marker: fields[1]})
	}
	return out
}

func reapWorkers(pids string) []recordedWorker {
	var killed []recordedWorker
	for _, w := range recordedWorkers(pids) {
		if workerAlive(w.pid, w.marker) {
			reapPID(w.pid)
			killed = append(killed, w)
		}
	}
	return killed
}

func workersGone(t *testing.T, pids string) {
	t.Helper()
	waiting := reapWorkers(pids)
	deadline := time.Now().Add(workerReap)
	for len(waiting) > 0 {
		kept := waiting[:0]
		for _, w := range waiting {
			if workerAlive(w.pid, w.marker) {
				kept = append(kept, w)
			}
		}
		waiting = kept
		if len(waiting) == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, w := range waiting {
		t.Errorf("worker %d outlived its terminal and a second kill, so its worktree stays locked", w.pid)
	}
}

func workerAlive(pid int, marker string) bool {
	m, err := luvus.ProcStartMarker(pid)
	return err == nil && m == marker
}

func TestTheCodexMCPHelperIsNotRecordedAsAWorker(t *testing.T) {
	dir := t.TempDir()
	pids := filepath.Join(dir, "pids")
	bin := fakebin.Install(t, dir, "codex", "fake", map[string]string{"pidout": pids, "codexmcp": "1", "stdout": "[]"})
	for _, helper := range [][]string{{"mcp", "list", "--json"}, {"--version"}} {
		if out, err := exec.Command(bin, helper...).CombinedOutput(); err != nil {
			t.Fatalf("codex %q: %v: %s", helper, err, out)
		}
		if _, err := os.Stat(pids); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the helper call %q recorded itself as a worker: %v", helper, err)
		}
	}
	if out, err := exec.Command(bin, "exec", "PROMPT").CombinedOutput(); err != nil {
		t.Fatalf("codex exec: %v: %s", err, out)
	}
	if w := recordedWorkers(pids); len(w) != 1 {
		t.Fatalf("workers recorded = %v, want the one worker", w)
	}
}

func worktreesGone(t *testing.T, pids, dir string) {
	t.Helper()
	deadline := time.Now().Add(workerReap)
	for {
		err := os.RemoveAll(dir)
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			for _, w := range reapWorkers(pids) {
				t.Errorf("worker %d outlived its terminal and a second kill, so its worktree stays locked", w.pid)
			}
			t.Errorf("worktrees are still in use after the worker reap: %v", err)
			return
		}
		reapWorkers(pids)
		time.Sleep(10 * time.Millisecond)
	}
}

func (fx *attemptFixture) start() string {
	fx.h.t.Helper()
	return fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
}

func (fx *attemptFixture) awaitWorker() {
	fx.h.t.Helper()
	pids := filepath.Join(fx.h.vars["PATH"], "pids")
	eventually(fx.h.t, func() bool {
		return slices.ContainsFunc(recordedWorkers(pids), func(w recordedWorker) bool { return workerAlive(w.pid, w.marker) })
	})
}

func (rt *fakeRuntime) explained() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.explains
}
