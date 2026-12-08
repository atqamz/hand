package board_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

const claudeSession = "0f8fad5b-d9cb-469f-a165-70867728950e"

type fixture struct {
	st       *state.Store
	srv      *fakeuhp.Server
	mu       sync.Mutex
	calls    [][]string
	fail     error
	warn     string
	explains int
	status   string
	panes    map[string]string
	screens  map[string]string
	hint     string
	revision int
	screen   string
	claude   string
	options  board.Options
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	fx := &fixture{st: open(t), status: "working", revision: 7, screen: "Trust this folder?\n❯ 1. Yes", claude: t.TempDir()}
	fx.srv = fakeuhp.Start(t, fakeuhp.ShortSocket(t))
	fx.srv.Handle("agent.explain", func(raw json.RawMessage) (any, error) {
		fx.mu.Lock()
		defer fx.mu.Unlock()
		fx.explains++
		var p struct{ Pane string }
		_ = json.Unmarshal(raw, &p)
		status, ok := fx.panes[p.Pane]
		if !ok {
			status = fx.status
		}
		return map[string]any{"pane": p.Pane, "agent": "claude", "status": status, "state_evidence": map[string]any{"blocked_hint": fx.hint}}, nil
	})
	fx.srv.Handle("agent.read", func(raw json.RawMessage) (any, error) {
		fx.mu.Lock()
		defer fx.mu.Unlock()
		var p struct{ Target string }
		_ = json.Unmarshal(raw, &p)
		text := fx.screen
		if own, ok := fx.screens[p.Target]; ok {
			text = own
		}
		return map[string]any{"text": text, "content_revision": fx.revision, "terminal_id": "t1"}, nil
	})
	fx.options = board.Options{
		Controls:   true,
		Control:    fx.control,
		Luvus:      luvus.Client{Socket: fx.srv.Socket},
		Transcript: &transcript.Reader{Paths: transcript.Paths{Claude: fx.claude}},
		Home:       t.TempDir(),
		Harness:    harness.Env{Path: pathWith(t, "claude", "codex", "opencode", "agy", "omp")},
	}
	return fx
}

func pathWith(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func (fx *fixture) control(_ context.Context, args ...string) (string, error) {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	fx.calls = append(fx.calls, args)
	return fx.warn, fx.fail
}

func (fx *fixture) called() [][]string {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return slices.Clone(fx.calls)
}

func (fx *fixture) explained() int {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return fx.explains
}

func (fx *fixture) handler() http.Handler {
	o := fx.options
	if o.Zone == nil {
		o.Zone = time.UTC
	}
	return board.New(fx.st, token, o)
}

func (fx *fixture) supervisor(t *testing.T, status, generation string) {
	t.Helper()
	ctx := context.Background()
	sup, err := fx.st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}, Session: claudeSession})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: generation, TerminalID: "t1", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if status != state.AttemptRunning {
		if _, err := fx.st.EndSupervisor(ctx, sup.ID, status, "test"); err != nil {
			t.Fatal(err)
		}
	}
}

func get(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	rec := request(h, "GET", path, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d:\n%s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func contains(t *testing.T, what, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Fatalf("%s missing %q:\n%s", what, w, body)
		}
	}
}

func lacks(t *testing.T, what, body string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(body, n) {
			t.Fatalf("%s should not hold %q:\n%s", what, n, body)
		}
	}
}

func claudeLog(t *testing.T, fx *fixture, lines []string) {
	t.Helper()
	dir := filepath.Join(fx.claude, "projects", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(dir, claudeSession+".*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(strings.Join(lines, "\n") + "\n")
	if _, err := f.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		err := os.Rename(f.Name(), filepath.Join(dir, claudeSession+".jsonl"))
		if err == nil {
			return
		}
		if time.Now().After(end) {
			t.Fatal(err)
		}
	}
}
