package board_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

func TestAPIAttemptCarriesTheWorkersNewestLine(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	task, err := fx.st.AddTask(ctx, "hand", "Round the cart total", "")
	if err != nil {
		t.Fatal(err)
	}
	if task, err = fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	const session = "11111111-2222-4333-8444-555555555555"
	a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{
		TaskID: task.ID, Harness: "claude", Model: "sonnet", Effort: "medium",
		Argv: []string{"/bin/claude", "--session-id", session, "brief"},
	}, filepath.Join(t.TempDir(), "worktrees"))
	if err != nil {
		t.Fatal(err)
	}
	if a, err = fx.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "3", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(fx.claude, "projects", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	at := frozen.Add(-40 * time.Second).Format(time.RFC3339)
	lines := []string{
		`{"type":"user","timestamp":"` + frozen.Add(-50*time.Second).Format(time.RFC3339) + `","message":{"role":"user","content":"start"}}`,
		`{"type":"assistant","timestamp":"` + at + `","message":{"id":"m1","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"Runs go test ./internal/cart after changing the rounding in total.go"}]}}`,
		`{"type":"user","timestamp":"` + frozen.Format(time.RFC3339) + `","message":{"role":"user","content":"next"}}`,
	}
	if err := os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ref := state.AttemptRef(a.ID)
	raw := apiRaw(t, fx.handler(), "/api/v1/attempt/"+ref)
	var env struct {
		Data board.APIAttemptDetail `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Doing == nil || env.Data.Doing.Text != "Runs go test ./internal/cart after changing the rounding in total.go" || env.Data.Doing.At != at {
		t.Fatalf("%s doing = %+v", ref, env.Data.Doing)
	}
	if !strings.Contains(raw, `"doing":{"text":"Runs go test ./internal/cart after changing the rounding in total.go","at":"`+at+`"}`) {
		t.Fatalf("doing JSON missing:\n%s", raw)
	}
	_, none := apiInto[board.APIAttemptDetail](t, fx.handler(), "/api/v1/attempt/a2")
	if none.Doing != nil {
		t.Fatalf("an attempt with no transcript has doing %+v", none.Doing)
	}
}

type slowClaudeFile struct {
	*os.File
	delay time.Duration
}

func (f *slowClaudeFile) Read(p []byte) (int, error) {
	time.Sleep(f.delay)
	if len(p) > 128 {
		p = p[:128]
	}
	return f.File.Read(p)
}

func TestAPIAttemptDoingRespectsADeadlineForClaude(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	task, err := fx.st.AddTask(ctx, "hand", "Claude work", "")
	if err != nil {
		t.Fatal(err)
	}
	if task, err = fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	const session = "22222222-3333-4444-8555-666666666666"
	a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{
		TaskID: task.ID, Harness: "claude", Model: "sonnet", Effort: "low",
		Argv: []string{"/bin/claude", "--session-id", session, "brief"},
	}, filepath.Join(t.TempDir(), "worktrees"))
	if err != nil {
		t.Fatal(err)
	}
	if a, err = fx.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "3", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(fx.claude, "projects", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for range 100 {
		body.WriteString(`{"type":"user","timestamp":"2026-10-31T04:40:00Z","message":{"role":"user","content":"keep going"}}` + "\n")
	}
	body.WriteString(`{"type":"assistant","timestamp":"2026-10-31T04:41:00Z","message":{"id":"m1","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"Still working."}]}}` + "\n")
	if err := os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(body.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.options.Transcript.OpenFile = func(name string) (transcript.OpenedFile, error) {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		if filepath.Base(name) != session+".jsonl" {
			return f, nil
		}
		return &slowClaudeFile{File: f, delay: 25 * time.Millisecond}, nil
	}
	h := fx.handler()
	reqCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	path := "/api/v1/attempt/" + state.AttemptRef(a.ID)
	req := httptest.NewRequest("GET", path, nil).WithContext(reqCtx)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rec, req)
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("GET %s took %v with a slow Claude transcript", path, took)
	}
	if rec.Code != 200 {
		t.Fatalf("GET %s = %d:\n%s", path, rec.Code, rec.Body.String())
	}
	var env struct {
		Data board.APIAttemptDetail `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Task.Title != "Claude work" {
		t.Fatalf("base detail lost its task: %+v", env.Data.Task)
	}
	if env.Data.Doing != nil {
		t.Fatalf("a Claude read past its deadline has doing %+v", env.Data.Doing)
	}
}

func TestAPIAttemptDoingIsBoundedWhenOpencodeExportHangs(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	bin := fakebin.Install(t, t.TempDir(), "opencode", "opencode", map[string]string{
		"count":  filepath.Join(t.TempDir(), "count"),
		"sleep":  "5s",
		"export": `{"messages":[]}`,
	})
	fx.options.Transcript.Paths.Opencode = bin
	fx.options.Transcript.Paths.OpencodeData = t.TempDir()
	ctx := context.Background()
	task, err := fx.st.AddTask(ctx, "hand", "Slow export", "")
	if err != nil {
		t.Fatal(err)
	}
	if task, err = fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{
		TaskID: task.ID, Harness: "opencode", Model: "sonnet", Effort: "medium",
		Argv: []string{"/bin/opencode", "--session", "ses_slow"},
	}, filepath.Join(t.TempDir(), "worktrees"))
	if err != nil {
		t.Fatal(err)
	}
	if a, err = fx.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "3", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	path := "/api/v1/attempt/" + state.AttemptRef(a.ID)
	behind := time.Now()
	rec := request(h, "GET", path, nil, true)
	took := time.Since(behind)
	if rec.Code != 200 {
		t.Fatalf("GET %s = %d:\n%s", path, rec.Code, rec.Body.String())
	}
	if took > 4*time.Second {
		t.Fatalf("GET %s took %v with a slow export", path, took)
	}
	var env struct {
		Data board.APIAttemptDetail `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Doing != nil {
		t.Fatalf("a hung export has doing %+v", env.Data.Doing)
	}
}

func TestAPIAttemptDoingReadsARelativeOmpAgentFolder(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	home := t.TempDir()
	fx.options.Transcript.Paths.Omp = filepath.Join(t.TempDir(), "fleet-omp")
	getenv := func(k string) string {
		switch k {
		case "HOME":
			return home
		case "PI_CODING_AGENT_DIR":
			return ".omp-agent"
		}
		return ""
	}
	fx.options.Harness.Getenv = getenv
	ctx := context.Background()
	task, err := fx.st.AddTask(ctx, "hand", "OMP work", "")
	if err != nil {
		t.Fatal(err)
	}
	if task, err = fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	const marker = "omp relative marker"
	a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{
		TaskID: task.ID, Harness: "omp", Model: "gpt", Effort: "low",
		Argv: []string{"omp", "--print", marker},
	}, filepath.Join(t.TempDir(), "worktrees"))
	if err != nil {
		t.Fatal(err)
	}
	if a, err = fx.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "3", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	created, err := time.Parse(time.RFC3339Nano, a.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	at := created.Add(time.Second).UTC().Format(time.RFC3339Nano)
	said := created.Add(2 * time.Second).UTC().Format(time.RFC3339Nano)
	folder := harness.OmpAgent(getenv, a.Worktree)
	dir := filepath.Join(folder, "sessions", "-work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := strings.Join([]string{
		`{"type":"session","version":3,"id":"ompdoing1","timestamp":"` + at + `","cwd":` + strconv.Quote(a.Worktree) + `}`,
		`{"type":"message","timestamp":"` + at + `","message":{"role":"user","content":[{"type":"text","text":"` + marker + `"}]}}`,
		`{"type":"message","timestamp":"` + said + `","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Checked the failing test."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "x_ompdoing1.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, detail := apiInto[board.APIAttemptDetail](t, fx.handler(), "/api/v1/attempt/"+state.AttemptRef(a.ID))
	if detail.Doing == nil || detail.Doing.Text != "Checked the failing test." || detail.Doing.At != said {
		t.Fatalf("doing = %+v, want the relative OMP folder line", detail.Doing)
	}
}

func TestAPIDocsListTheAttemptDoingField(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "api.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "`AttemptDetail`: attempt, task, state, brief, model_note, duration, reports, events, delivered, transcript, `doing`"
	if !strings.Contains(string(doc), want) {
		t.Fatalf("docs/api.md route row lacks %q", want)
	}
}
