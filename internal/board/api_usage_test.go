package board_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestAPITaskUsage(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	if err := fx.st.StoreUsage(ctx, state.Usage{Kind: state.UsageAttempt, ID: 1, TaskID: 1, Model: "sonnet", EndedAt: frozen.UTC().Format(time.RFC3339Nano), Input: 100, CacheWrite: 10, CacheRead: 20, Output: 30}); err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/t1")
	if detail.Usage == nil || !detail.Usage.Known || detail.Usage.Input != 100 || detail.Usage.CacheWrite != 10 || detail.Usage.CacheRead != 20 || detail.Usage.Output != 30 || detail.Usage.Total != 160 {
		t.Fatalf("usage = %+v", detail.Usage)
	}
}

func TestAPITaskUsageUnknownWithoutNumbers(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/t1")
	if detail.Usage == nil || detail.Usage.Known {
		t.Fatalf("usage = %+v, want present but unknown", detail.Usage)
	}
}

func TestAPITaskUsageIncludesARunningAttempt(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	task, err := fx.st.AddTask(ctx, "hand", "Live", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	session := "11111111-1111-4111-8111-111111111111"
	a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "sonnet", Argv: []string{"/bin/claude", "--session-id", session}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t2", PaneID: "4", PID: 2, StartMarker: "2"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(fx.claude, "projects", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","timestamp":"2026-11-01T04:59:00Z","message":{"id":"m1","model":"claude-sonnet-4-5","stop_reason":"end_turn","usage":{"input_tokens":11,"cache_creation_input_tokens":12,"cache_read_input_tokens":13,"output_tokens":14},"content":[{"type":"text","text":"x"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/"+state.TaskRef(task.ID))
	if detail.Usage == nil || !detail.Usage.Known || detail.Usage.Input != 11 || detail.Usage.CacheWrite != 12 || detail.Usage.CacheRead != 13 || detail.Usage.Output != 14 || detail.Usage.Total != 50 {
		t.Fatalf("usage = %+v", detail.Usage)
	}
}

func liveUsageAttempt(t *testing.T, fx *fixture) (string, func()) {
	t.Helper()
	ctx := context.Background()
	task, err := fx.st.AddTask(ctx, "hand", "Live", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	session := "22222222-2222-4222-8222-222222222222"
	a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "sonnet", Argv: []string{"/bin/claude", "--session-id", session}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t3", PaneID: "5", PID: 3, StartMarker: "3"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(fx.claude, "projects", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, session+".jsonl")
	line := func(id string, input int) string {
		return `{"type":"assistant","timestamp":"2026-11-01T04:59:00Z","message":{"id":"` + id + `","model":"claude-sonnet-4-5","stop_reason":"end_turn","usage":{"input_tokens":` + strconv.Itoa(input) + `,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0},"content":[{"type":"text","text":"x"}]}}` + "\n"
	}
	if err := os.WriteFile(path, []byte(line("m1", 11)), 0o600); err != nil {
		t.Fatal(err)
	}
	return state.TaskRef(task.ID), func() {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(line("m2", 5)); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAPITaskCursorMovesWhenLiveUsageChanges(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.options.Tick = time.Hour
	ref, spend := liveUsageAttempt(t, fx)
	h := fx.handler()
	env, first := apiInto[board.APITaskDetail](t, h, "/api/v1/task/"+ref)
	if first.Usage == nil || first.Usage.Input != 11 {
		t.Fatalf("usage before = %+v", first.Usage)
	}
	spend()
	rec := pollCursor(t, h, "/api/v1/task/"+ref, env.Cursor)
	if rec.Code != http.StatusOK {
		t.Fatalf("live usage change left the cursor unchanged (%d):\n%s", rec.Code, rec.Body.String())
	}
	if _, polled := apiBody[board.APITaskDetail](t, rec); polled.Usage == nil || polled.Usage.Input != 16 {
		t.Fatalf("usage in the poll body = %+v, want input 16", polled.Usage)
	}
	_, after := apiInto[board.APITaskDetail](t, h, "/api/v1/task/"+ref)
	if after.Usage == nil || after.Usage.Input != 16 {
		t.Fatalf("usage after = %+v, want input 16", after.Usage)
	}
}

func TestAPILiveUsageMovesNoOtherCursor(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	_, spend := liveUsageAttempt(t, fx)
	h := fx.handler()
	cursors := map[string]string{}
	for _, path := range []string{"/api/v1/status", "/api/v1/timeline", "/api/v1/tasks", "/api/v1/tasks?all=1", "/api/v1/projects", "/api/v1/task/t1"} {
		env, _ := apiInto[json.RawMessage](t, h, path)
		cursors[path] = env.Cursor
	}
	spend()
	nextTick()
	for path, cursor := range cursors {
		if rec := pollCursor(t, h, path, cursor); rec.Code != http.StatusNotModified {
			t.Errorf("GET %s after only live usage changed = %d, want 304", path, rec.Code)
		}
	}
}

func TestAPITaskCursorMovesWhenUsageIsStored(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	h := fx.handler()
	env, _ := apiInto[board.APITaskDetail](t, h, "/api/v1/task/t1")
	u := state.Usage{Kind: state.UsageAttempt, ID: 1, TaskID: 1, Model: "sonnet", EndedAt: frozen.UTC().Format(time.RFC3339Nano), Input: 100, CacheWrite: 10, CacheRead: 20, Output: 30}
	if err := fx.st.StoreUsage(ctx, u); err != nil {
		t.Fatal(err)
	}
	nextTick()
	rec := request(h, "GET", "/api/v1/task/t1?since="+url.QueryEscape(env.Cursor), nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage change left the cursor unchanged (%d):\n%s", rec.Code, rec.Body.String())
	}
	var next struct {
		Cursor string `json:"cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &next); err != nil {
		t.Fatal(err)
	}
	if next.Cursor == env.Cursor {
		t.Fatal("the cursor did not move with the usage row")
	}
	if err := fx.st.StoreUsage(ctx, u); err != nil {
		t.Fatal(err)
	}
	nextTick()
	if rec := request(h, "GET", "/api/v1/task/t1?since="+url.QueryEscape(next.Cursor), nil, true); rec.Code != http.StatusNotModified {
		t.Fatalf("an identical usage write moved the cursor (%d):\n%s", rec.Code, rec.Body.String())
	}
}
