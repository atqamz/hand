package board_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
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

func TestAPIDocsNameTheAttemptDoingField(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "api.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	for _, want := range []string{"`AttemptDetail`: attempt, task, state, brief, model_note, duration, reports, events, delivered, transcript, `doing`", "`AttemptDetail` carries `doing`"} {
		if !strings.Contains(text, want) {
			t.Errorf("docs/api.md lacks %q", want)
		}
	}
}
