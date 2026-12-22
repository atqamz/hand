package board_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

func pollBody(t *testing.T, rec *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("read = %d:\n%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Fleet json.RawMessage `json:"fleet"`
		Data  json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	return rec.Header().Get("X-Hand-Cursor"), string(env.Fleet) + string(env.Data)
}

func TestEveryInputOfTheAttemptReadMovesItsCursor(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	now := frozen
	db := filepath.Join(t.TempDir(), "hand.db")
	st, err := state.Open(db, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateFleet(ctx, "golden"); err != nil {
		t.Fatal(err)
	}
	fx.st = st
	fx.options.Now = func() time.Time { return now }
	copilot := t.TempDir()
	fx.options.Transcript = &transcript.Reader{Paths: transcript.Paths{Copilot: copilot}}
	const session = "0f0e0d0c-0b0a-4908-8706-050403020100"
	log := filepath.Join(copilot, "session-state", session, "events.jsonl")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(body); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	said := func(text string) string {
		return `{"type":"assistant.message","data":{"content":"` + text + `"},"timestamp":"2026-09-26T00:00:00Z"}` + "\n"
	}
	write(log, said("starting"))
	dirty := []string{"?? a.txt"}
	fx.options.Dirty = func(context.Context, int64) ([]string, error) { return dirty, nil }

	task := active(t, st, "Fix login")
	live, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "copilot", Model: "gpt-6-luna", Effort: "low", Argv: []string{"/bin/copilot", "--session-id", session, "brief"}}, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if live, err = st.AttemptRunning(ctx, live.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "3", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	kept := attempt(t, st, active(t, st, "Old work").ID, state.AttemptStopped, "stopped by operator")
	if err := st.KeepAttempt(ctx, kept.ID, "it has uncommitted changes"); err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	var report state.Report
	delivered := filepath.Join(fx.options.Home, "reports", "out.md")
	rows := []struct {
		name    string
		attempt int64
		change  func() error
	}{
		{"an attempt event", live.ID, func() error { return st.NoteAttempt(ctx, live.ID, "long", "working for 1h") }},
		{"a new report", live.ID, func() (err error) {
			report, err = st.AddReport(ctx, live.ID, state.ReportProgress, "Halfway\nDelivered: "+delivered)
			return err
		}},
		{"a delivered file that appears", live.ID, func() error {
			write(delivered, "done")
			return nil
		}},
		{"a report ack", live.ID, func() error { _, err := st.AckReport(ctx, report.ID, "operator"); return err }},
		{"a task edit", live.ID, func() error {
			title := "Fix the login"
			_, _, err := st.EditTask(ctx, task.ID, &title, nil)
			return err
		}},
		{"the duration", live.ID, func() error { now = now.Add(time.Minute); return nil }},
		{"the worker transcript", live.ID, func() error { write(log, said("finished")); return nil }},
		{"the fleet name", live.ID, func() error { _, err := st.RenameFleet(ctx, "silver"); return err }},
		{"the dirty list", kept.ID, func() error { dirty = append(dirty, "?? b.txt"); return nil }},
	}
	cursors := map[int64]string{}
	bodies := map[int64]string{}
	path := func(id int64) string { return "/api/v1/attempt/" + state.AttemptRef(id) }
	for _, id := range []int64{live.ID, kept.ID} {
		cursors[id], bodies[id] = pollBody(t, request(h, "GET", path(id), nil, true))
	}
	for _, row := range rows {
		id := row.attempt
		cursors[id], bodies[id] = pollBody(t, request(h, "GET", path(id), nil, true))
		if rec := pollCursor(t, h, path(id), cursors[id]); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Fatalf("before %s: unchanged poll = %d %s", row.name, rec.Code, rec.Body.String())
		}
		if err := row.change(); err != nil {
			t.Fatalf("%s: %v", row.name, err)
		}
		rec := pollCursor(t, h, path(id), cursors[id])
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: poll = %d, want 200", row.name, rec.Code)
		}
		cursor, body := pollBody(t, rec)
		if cursor == cursors[id] || body == bodies[id] {
			t.Fatalf("%s: cursor moved %t, body changed %t", row.name, cursor != cursors[id], body != bodies[id])
		}
		cursors[id] = cursor
	}

	raw, err := sql.Open("sqlite", "file:"+db)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`ALTER TABLE task RENAME TO task_gone`); err != nil {
		t.Fatal(err)
	}
	if rec := pollCursor(t, h, path(live.ID), cursors[live.ID]); rec.Code != http.StatusNotModified {
		t.Fatalf("an unchanged poll built the attempt before answering: %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(h, "GET", path(live.ID), nil, true); rec.Code == http.StatusOK {
		t.Fatal("the attempt was built without its task, so the check above proves nothing")
	}
}

func TestAWorkerScreenMovesOnlyTheStatusCursor(t *testing.T) {
	fx := newFixture(t)
	fx.options.Tick = apiTick
	fx.options.Now = func() time.Time { return frozen }
	blockedWorker(t, fx, "Fix login")
	fx.screen = "Proceed?\n❯ 1. Yes\n  2. No"
	h := fx.handler()
	paths := []string{"/api/v1/status", "/api/v1/tasks", "/api/v1/timeline"}
	cursors := map[string]string{}
	for _, path := range paths {
		cursors[path], _ = pollBody(t, request(h, "GET", path, nil, true))
	}
	rows := []struct {
		name   string
		change func()
	}{
		{"the screen text", func() { fx.screen = "Run it?\n❯ 1. Yes\n  2. No" }},
		{"the content revision", func() { fx.revision++ }},
	}
	for _, row := range rows {
		nextTick()
		for _, path := range paths {
			if rec := pollCursor(t, h, path, cursors[path]); rec.Code != http.StatusNotModified {
				t.Fatalf("before %s: unchanged %s = %d", row.name, path, rec.Code)
			}
		}
		fx.mu.Lock()
		row.change()
		fx.mu.Unlock()
		nextTick()
		cursors[paths[0]], _ = pollBody(t, pollCursor(t, h, paths[0], cursors[paths[0]]))
		for _, path := range paths[1:] {
			if rec := pollCursor(t, h, path, cursors[path]); rec.Code != http.StatusNotModified {
				t.Fatalf("%s moved the cursor of %s", row.name, path)
			}
		}
	}
}

func TestTheGaugeAndTheWorkerGraceMoveTheStatusCursor(t *testing.T) {
	clock := frozen.Add(-15 * time.Minute)
	fx := apiFixture(t, func() time.Time { return clock })
	blockedWorker(t, fx, "Fix login")
	h := fx.handler()
	cursor, last := pollBody(t, request(h, "GET", "/api/v1/status", nil, true))
	rows := []struct {
		name   string
		change func()
	}{
		{"the worker grace", func() { clock = frozen }},
		{"the supervisor context", func() {
			claudeLog(t, fx, []string{
				rec("user", ago(20), "status?", 0),
				rec("assistant", ago(19), "All good.", 0),
				`{"type":"assistant","timestamp":"` + ago(1) + `","message":{"model":"claude-opus-5-5","content":[]` + usage("", 72000) + `}}`,
			})
		}},
	}
	for _, row := range rows {
		nextTick()
		if rec := pollCursor(t, h, "/api/v1/status", cursor); rec.Code != http.StatusNotModified {
			t.Fatalf("before %s: unchanged status = %d", row.name, rec.Code)
		}
		row.change()
		nextTick()
		rec := pollCursor(t, h, "/api/v1/status", cursor)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s did not move the status cursor: %d", row.name, rec.Code)
		}
		next, data := pollBody(t, rec)
		if next == cursor || data == last {
			t.Fatalf("%s did not move the status:\n%s", row.name, data)
		}
		cursor, last = next, data
	}
}
