package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
)

var launchPrompt = regexp.MustCompile("^You are supervisor (s[0-9]+) of the Hand fleet \\S+\\. Follow AGENTS\\.md and load the `secondhand` skill: run `hand orient` now, then work from the operator's messages and from messages that start with \\[hand v1 wake\\]\\. `hand` is `([^`]+)`: when `hand` is not on your PATH, run that path, and never run another `hand`\\. Your fleet home is `([^`]+)`: when `hand orient` says you are not inside a fleet home, `cd` there or pass `--home`\\.$")

func newSupervisorFixture(t *testing.T) (*harness, *fakeRuntime) {
	t.Helper()
	h := newHarness(t)
	rt := startRuntime(t, fakeuhp.ShortSocket(t))
	h.vars["HAND_LUVUS_SOCKET"] = rt.srv.Socket
	h.vars["PATH"] = fakeBin(t)
	h.vars["HOME"] = t.TempDir()
	h.ok("init")
	return h, rt
}

func setWait(t *testing.T, p *time.Duration, d time.Duration) {
	t.Helper()
	old := *p
	*p = d
	t.Cleanup(func() { *p = old })
}

func has(t *testing.T, what, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Fatalf("%s = %q, missing %q", what, out, want)
		}
	}
}

func lacks(t *testing.T, what, out string, unwanted ...string) {
	t.Helper()
	for _, bad := range unwanted {
		if strings.Contains(out, bad) {
			t.Fatalf("%s = %q, holds %q", what, out, bad)
		}
	}
}

func startClaudeSupervisor(h *harness) string {
	h.t.Helper()
	return h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low")
}

func TestSupervisorStartLaunchesABackgroundTerminal(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	out := startClaudeSupervisor(h)
	call := rt.lastCreate()
	if call.Label != "hand-supervisor" || call.CWD != h.home {
		t.Fatalf("create = %+v", call)
	}
	argv := call.Command
	if len(argv) != 9 || filepath.Base(argv[0]) != exe("", "claude") || !slices.Equal(argv[1:3], []string{"--dangerously-skip-permissions", "--session-id"}) || !slices.Equal(argv[4:8], []string{"--model", "sonnet", "--effort", "low"}) {
		t.Fatalf("argv = %q", argv)
	}
	if m := launchPrompt.FindStringSubmatch(argv[8]); m == nil || m[1] != "s1" {
		t.Fatalf("prompt = %q", argv[8])
	} else if exe, err := os.Executable(); err != nil || m[2] != exe {
		t.Fatalf("prompt names Hand as %q, want %q (%v)", m[2], exe, err)
	} else if m[3] != call.CWD {
		t.Fatalf("prompt names the fleet home as %q, want %q", m[3], call.CWD)
	}
	has(t, "start", out, "supervisor: s1", "harness: claude", "status: running", "pane: 2", "session: "+argv[3])
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s1", "status: running", "session: "+argv[3], "agent: working", "pending: 0")
	if _, errOut, code := h.run("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low"); code != 3 || !strings.Contains(errOut, "already live") {
		t.Fatalf("second start code=%d stderr=%q", code, errOut)
	}
}

func TestSupervisorStartReusesTheLastSettings(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	if _, errOut, code := h.run("supervisor", "start"); code != 2 || !strings.Contains(errOut, "--harness") {
		t.Fatalf("first bare start code=%d stderr=%q", code, errOut)
	}
	startClaudeSupervisor(h)
	first := rt.lastCreate().Command[3]
	has(t, "stop", h.ok("supervisor", "stop"), "supervisor: s1", "status: stopped")
	has(t, "restart", h.ok("supervisor", "start"), "supervisor: s2", "status: running")
	argv := rt.lastCreate().Command
	if argv[2] != "--session-id" || argv[3] == first || !slices.Equal(argv[4:8], []string{"--model", "sonnet", "--effort", "low"}) {
		t.Fatalf("argv = %q, first session %s", argv, first)
	}
	if m := launchPrompt.FindStringSubmatch(argv[8]); m == nil || m[1] != "s2" {
		t.Fatalf("prompt = %q", argv[8])
	}
}

func newMovedSupervisorFixture(t *testing.T) (*harness, *fakeRuntime) {
	t.Helper()
	h := newHarness(t)
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", parent)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", parent)
	}
	home := filepath.Join(parent, "fleet-hand")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	h.home, h.cwd = home, home
	h.vars["HOME"] = parent
	h.vars["PATH"] = fakeBin(t)
	rt := startRuntime(t, fakeuhp.ShortSocket(t))
	h.vars["HAND_LUVUS_SOCKET"] = rt.srv.Socket
	h.ok("init")
	return h, rt
}

func supervisorPane(t *testing.T, out string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^pane: (\S+)$`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no pane in %q", out)
	}
	return m[1]
}

func explains(rt *fakeRuntime) int { return len(rt.srv.Calls("agent.explain")) }

func publishStatus(fx *attemptFixture, pane, status string) {
	fx.rt.set(func(rt *fakeRuntime) { rt.status = status })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": pane, "status": status, "agent": "claude"})
}

func holdSupervisorDelivery(t *testing.T, home string) func() {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, "locks"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(home, "locks", "supervisor.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := flock.Lock(f, true); !ok || err != nil {
		t.Fatalf("held the supervisor delivery lock: %v, %v", ok, err)
	}
	var once sync.Once
	release := func() { once.Do(func() { _ = flock.Release(f) }) }
	t.Cleanup(release)
	return release
}

func openStore(t *testing.T, h *harness) *state.Store {
	t.Helper()
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func opencodeSupervisor(t *testing.T, h *harness, rt *fakeRuntime, keys func(n int32)) {
	t.Helper()
	fakebin.Install(t, h.vars["PATH"], "opencode", "fake", map[string]string{"on session": "[]\n", "on api": "", "sleep": "300s"})
	rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.revision, rt.status = "  ┃  You are supervisor s1 of the Hand fleet\n  "+opencodeBar+"\n", 7, "idle"
	})
	var calls atomic.Int32
	rt.srv.Handle("agent.keys", func(params json.RawMessage) (any, error) {
		var p struct {
			Keys []string `json:"keys"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		rt.mu.Lock()
		rt.keyed = append(rt.keyed, strings.Join(p.Keys, "+"))
		rt.mu.Unlock()
		keys(calls.Add(1))
		return map[string]any{"type": "ok"}, nil
	})
}

func resumedArgv(t *testing.T, rt *fakeRuntime, session, model, effort string) {
	t.Helper()
	argv := rt.lastCreate().Command
	if !slices.Equal(argv[1:], []string{"--dangerously-skip-permissions", "--resume", session, "--model", model, "--effort", effort}) {
		t.Fatalf("argv = %q", argv)
	}
}

func codexCache(t *testing.T, h *harness) {
	t.Helper()
	dir := filepath.Join(h.vars["HOME"], ".codex")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(`{"models":[{"slug":"gpt-6-luna","supported_reasoning_levels":[{"effort":"low"}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func startAgySupervisor(t *testing.T, h *harness, rt *fakeRuntime) string {
	t.Helper()
	rt.set(func(rt *fakeRuntime) { rt.screen, rt.afterScreen = trustScreen(h.home), "> \n" })
	return h.ok("supervisor", "start", "--harness", "agy", "--model", "gemini-3.8-flash-low")
}

func ompSessions(t *testing.T, h *harness) string {
	t.Helper()
	dir := filepath.Join(h.vars["HOME"], ".omp", "agent", "sessions", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func ompConversation(t *testing.T, dir, id, cwd, prompt string, at time.Time) string {
	t.Helper()
	header := `{"type":"session","version":3,"id":"` + id + `","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","cwd":` + strconv.Quote(cwd) + `}` + "\n"
	user := `{"type":"message","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","message":{"role":"user","content":[{"type":"text","text":` + strconv.Quote(prompt) + `}]}}` + "\n"
	path := filepath.Join(dir, at.UTC().Format("2006-01-02T15-04-05-000Z")+"_"+id+".jsonl")
	if err := os.WriteFile(path, []byte(header+user), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func agyConversations(t *testing.T, h *harness) string {
	t.Helper()
	dir := filepath.Join(h.vars["HOME"], ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func firstSession(t *testing.T, h *harness) string {
	t.Helper()
	sups, err := openStore(t, h).Supervisors(context.Background())
	if err != nil || len(sups) == 0 {
		t.Fatalf("supervisors = %+v, %v", sups, err)
	}
	for _, s := range sups {
		if s.ID == 1 {
			return s.Session
		}
	}
	t.Fatal("no s1")
	return ""
}

func TestSupervisorStartWithTheThreeFlagsNeedsNoEarlierSupervisor(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	policy := `{}`
	if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	has(t, "start", h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "medium"), "supervisor: s1", "harness: claude", "status: running")
}

func TestSupervisorStartWithNoFlagsAndNoEarlierSupervisorGivesTheFlags(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	if _, errOut, code := h.run("supervisor", "start"); code != 2 || !strings.Contains(errOut, "there is no earlier supervisor to copy; give --harness, --model and --effort") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestSupervisorStartProfileIsAnUnknownFlag(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	if _, errOut, code := h.run("supervisor", "start", "--profile", "deep"); code != 2 || !strings.Contains(errOut, "-profile") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}
