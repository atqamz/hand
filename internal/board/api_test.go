package board_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

func apiSeed(t *testing.T, fx *fixture) {
	t.Helper()
	ctx := context.Background()
	if _, err := fx.st.AddProject(ctx, "hand", handRepo, ""); err != nil {
		t.Fatal(err)
	}
	active := func(title string) state.Task {
		task, err := fx.st.AddTask(ctx, "hand", title, "")
		if err != nil {
			t.Fatal(err)
		}
		if task, err = fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
			t.Fatal(err)
		}
		return task
	}
	start := func(taskID int64, harness, model, effort string, end, reason string) state.Attempt {
		a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{TaskID: taskID, Harness: harness, Model: model, Effort: effort, Argv: []string{"/bin/" + harness, "x"}}, filepath.Join(t.TempDir(), "worktrees"))
		if err != nil {
			t.Fatal(err)
		}
		if end == state.AttemptFailed {
			if a, err = fx.st.EndAttempt(ctx, a.ID, end, reason); err != nil {
				t.Fatal(err)
			}
			return a
		}
		if a, err = fx.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "3", PID: 1, StartMarker: "1"}); err != nil {
			t.Fatal(err)
		}
		if end != state.AttemptRunning {
			if a, err = fx.st.EndAttempt(ctx, a.ID, end, reason); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}
	one := active("Fix login")
	if _, err := fx.st.SetPlan(ctx, one.ID, "1. reproduce\n2. fix the cookie\n3. add a regression test"); err != nil {
		t.Fatal(err)
	}
	a1 := start(one.ID, "claude", "sonnet", "low", state.AttemptRunning, "")
	if _, err := fx.st.AddReport(ctx, a1.ID, state.ReportDone, "Cookie fixed\nPR: https://github.com/example/hand/pull/42\n\nAll tests pass."); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Ask(ctx, one.ID, "Keep the old cookie name?\n\n1. Yes, keep it\n2. No, rename it"); err != nil {
		t.Fatal(err)
	}
	two := active("Flaky test in the nightly pipeline on the arm64 macOS runner after the dependency bump")
	start(two.ID, "codex", "gpt-6-luna", "low", state.AttemptFailed, "launch did not finish: the worktree already exists at a path that is not ours")
	three := active("Docs")
	a3 := start(three.ID, "claude", "sonnet", "low", state.AttemptRunning, "")
	if _, err := fx.st.AddReport(ctx, a3.ID, state.ReportProgress, "Halfway there"); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Write docs", "Add dark mode toggle", "Rename the cookie"} {
		if _, err := fx.st.AddTask(ctx, "hand", title, ""); err != nil {
			t.Fatal(err)
		}
	}
}

const apiTick = 40 * time.Millisecond

func nextTick() { time.Sleep(2 * apiTick) }

func apiFixture(t *testing.T, now func() time.Time) *fixture {
	t.Helper()
	fx := newFixture(t)
	fx.st = openNow(t, "f00000000e0aa")
	fx.options.Now = now
	fx.options.Controls = true
	fx.options.Base = ""
	fx.options.Tick = apiTick
	if _, err := fx.st.RenameFleet(context.Background(), "golden"); err != nil {
		t.Fatal(err)
	}
	fx.supervisor(t, state.AttemptRunning, "gen-1")
	apiSeed(t, fx)
	claudeLog(t, fx, []string{
		rec("user", ago(20), "status?", 0),
		rec("assistant", ago(19), "All good.", 0),
	})
	return fx
}

func apiInto[T any](t *testing.T, h http.Handler, path string) (board.APIEnvelope, T) {
	t.Helper()
	rec := request(h, "GET", path, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d:\n%s", path, rec.Code, rec.Body.String())
	}
	var env struct {
		Version     int             `json:"version"`
		Fleet       board.APIFleet  `json:"fleet"`
		Cursor      string          `json:"cursor"`
		GeneratedAt string          `json:"generated_at"`
		Receipt     string          `json:"receipt"`
		Warn        string          `json:"warn"`
		Data        json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("GET %s is not the envelope: %v:\n%s", path, err, rec.Body.String())
	}
	var data T
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("GET %s data: %v:\n%s", path, err, env.Data)
	}
	return board.APIEnvelope{Version: env.Version, Fleet: env.Fleet, Cursor: env.Cursor, GeneratedAt: env.GeneratedAt, Receipt: env.Receipt, Warn: env.Warn, Data: data}, data
}

func testAPIError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) board.APIError {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d:\n%s", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type = %q", ct)
	}
	var body board.APIErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error is not JSON: %v:\n%s", err, rec.Body.String())
	}
	if body.Error.Status != status || body.Error.Code != code || body.Error.Message == "" {
		t.Fatalf("error = %+v, want %d %s", body.Error, status, code)
	}
	return body.Error
}

func apiPost(t *testing.T, h http.Handler, path string, body any, csrf string, cookie bool) *httptest.ResponseRecorder {
	t.Helper()
	var raw io.Reader = strings.NewReader("")
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		raw = bytes.NewReader(b)
	}
	req := httptest.NewRequest("POST", path, raw)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		req.Header.Set("X-Hand-CSRF", csrf)
	}
	if cookie {
		req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func apiPostRaw(t *testing.T, h http.Handler, path, body, csrf string, cookie bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("X-Hand-CSRF", csrf)
	}
	if cookie {
		req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func apiBody[T any](t *testing.T, rec *httptest.ResponseRecorder) (board.APIEnvelope, T) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("POST = %d:\n%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Version     int             `json:"version"`
		Fleet       board.APIFleet  `json:"fleet"`
		Cursor      string          `json:"cursor"`
		GeneratedAt string          `json:"generated_at"`
		Receipt     string          `json:"receipt"`
		Warn        string          `json:"warn"`
		Data        json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("POST is not the envelope: %v:\n%s", err, rec.Body.String())
	}
	var data T
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("POST data: %v:\n%s", err, env.Data)
	}
	return board.APIEnvelope{Version: env.Version, Fleet: env.Fleet, Cursor: env.Cursor, GeneratedAt: env.GeneratedAt, Receipt: env.Receipt, Warn: env.Warn, Data: data}, data
}

func TestAPIGolden(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	for _, c := range []struct{ name, path string }{
		{"status", "/api/v1/status"},
		{"models", "/api/v1/models"},
		{"timeline", "/api/v1/timeline"},
		{"tasks", "/api/v1/tasks"},
		{"tasks-search", "/api/v1/tasks/search?status=all"},
		{"projects", "/api/v1/projects"},
		{"task", "/api/v1/task/t1"},
		{"attempt-running", "/api/v1/attempt/a1"},
		{"attempt-failed", "/api/v1/attempt/a2"},
		{"decision", "/api/v1/decision/d1"},
		{"report", "/api/v1/report/r1"},
	} {
		t.Run(c.name, func(t *testing.T) { checkAPIGolden(t, h, c.name, c.path) })
	}
}

func TestAPINestedGolden(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	kid, err := fx.st.AddTaskUnder(ctx, 1, "hand", "Cover the cookie rename with a regression test", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AddTaskUnder(ctx, kid.ID, "hand", "Run it on Safari", ""); err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	for _, c := range []struct{ name, path string }{
		{"tasks-nested", "/api/v1/tasks"},
		{"task-parent", "/api/v1/task/t1"},
		{"task-child", "/api/v1/task/t7"},
	} {
		t.Run(c.name, func(t *testing.T) { checkAPIGolden(t, h, c.name, c.path) })
	}
}

func checkAPIGolden(t *testing.T, h http.Handler, name, path string) {
	t.Helper()
	rec := request(h, "GET", path, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d:\n%s", path, rec.Code, rec.Body.String())
	}
	var out bytes.Buffer
	if err := json.Indent(&out, rec.Body.Bytes(), "", "  "); err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	out.WriteByte('\n')
	if strings.Contains(out.String(), `"worktree":`) || strings.Contains(out.String(), `"launch":`) {
		t.Fatalf("GET %s returns a host path field:\n%s", path, out.String())
	}
	file := filepath.Join("testdata", "api", name+".json")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (run with UPDATE_GOLDEN=1 to write it)", err)
	}
	if out.String() != string(want) {
		t.Fatalf("GET %s does not match %s:\n%s", path, file, out.String())
	}
}

func needItem(t *testing.T, h http.Handler, kind string) (board.APIStatus, board.APINeed) {
	t.Helper()
	_, st := apiInto[board.APIStatus](t, h, "/api/v1/status")
	for _, n := range st.Needs.Items {
		if n.Kind == kind {
			return st, n
		}
	}
	t.Fatalf("no %s item in %+v", kind, st.Needs.Items)
	return st, board.APINeed{}
}

func apiUnescape(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	v := rec.Header().Get(name)
	if v == "" {
		return ""
	}
	got, err := url.PathUnescape(v)
	if err != nil {
		t.Fatalf("%s = %q: %v", name, v, err)
	}
	return got
}

func TestAPISupervisorGoldens(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.status = "blocked"
	fx.screen = "Allow Bash?\n❯ 1. Yes\n  2. No"
	fx.options.Control = func(context.Context, ...string) (string, error) { return "", nil }
	h := fx.handler()
	_, st := apiInto[board.APIStatus](t, h, "/api/v1/status")
	keys := st.Supervisor.Keys
	for _, c := range []struct {
		name string
		path string
		body any
	}{
		{"status-blocked", "/api/v1/status", nil},
		{"supervisor-started", "/api/v1/supervisor/start", nil},
		{"supervisor-keys", "/api/v1/supervisor/keys", map[string]any{"keys": []string{"down", "enter"}, "revision": keys.Revision, "digest": keys.Digest, "after": keys.Pressed, "ref": "s1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			if c.body == nil && c.path == "/api/v1/status" {
				rec = request(h, "GET", c.path, nil, true)
			} else {
				rec = apiPost(t, h, c.path, c.body, token, true)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d:\n%s", c.path, c.name, rec.Code, rec.Body.String())
			}
			var out bytes.Buffer
			if err := json.Indent(&out, rec.Body.Bytes(), "", "  "); err != nil {
				t.Fatal(err)
			}
			out.WriteByte('\n')
			file := filepath.Join("testdata", "api", c.name+".json")
			if os.Getenv("UPDATE_GOLDEN") != "" {
				if err := os.WriteFile(file, out.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("%v (run with UPDATE_GOLDEN=1 to write it)", err)
			}
			if out.String() != string(want) {
				t.Fatalf("%s does not match %s:\n%s", c.name, file, out.String())
			}
		})
	}
}

func TestAPIMutationGolden(t *testing.T) {
	for _, c := range []struct {
		name string
		path string
		body any
	}{
		{"decision-answered", "/api/v1/decision/d1/answer", map[string]string{"choice": "1. Yes, keep it", "note": "keep the docs"}},
		{"report-acked", "/api/v1/report/r1/ack", nil},
		{"message-sent", "/api/v1/message", map[string]string{"text": "hello from the desktop"}},
		{"supervisor-started-with-choice", "/api/v1/supervisor/start", map[string]string{"harness": "claude", "model": "sonnet", "effort": "low"}},
		{"supervisor-switched", "/api/v1/supervisor/switch", map[string]string{"ref": "s1", "model": "opus", "effort": "high"}},
		{"models-refreshed", "/api/v1/models/refresh", map[string]string{"harness": "copilot"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := apiFixture(t, func() time.Time { return frozen })
			if c.name == "message-sent" {
				fx.options.Control = func(ctx context.Context, call ...string) (string, error) {
					if len(call) == 4 && call[2] == "--text" {
						_, err := fx.st.AddSupervisorInput(ctx, call[3])
						return "", err
					}
					return "", nil
				}
			}
			rec := apiPost(t, fx.handler(), c.path, c.body, token, true)
			if rec.Code != http.StatusOK {
				t.Fatalf("POST %s = %d:\n%s", c.path, rec.Code, rec.Body.String())
			}
			var out bytes.Buffer
			if err := json.Indent(&out, rec.Body.Bytes(), "", "  "); err != nil {
				t.Fatal(err)
			}
			out.WriteByte('\n')
			file := filepath.Join("testdata", "api", c.name+".json")
			if os.Getenv("UPDATE_GOLDEN") != "" {
				if err := os.WriteFile(file, out.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("%v (run with UPDATE_GOLDEN=1 to write it)", err)
			}
			if out.String() != string(want) {
				t.Fatalf("POST %s does not match %s:\n%s", c.path, file, out.String())
			}
		})
	}
}

func TestAPIDeliveredGolden(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	claudeLog(t, fx, []string{
		rec("user", ago(20), "status?", 0),
		rec("assistant", ago(19), "All good.", 0),
		rec("user", ago(20), "hello from the desktop", 0),
	})
	fx.options.Control = func(ctx context.Context, call ...string) (string, error) {
		if len(call) == 4 && call[2] == "--text" {
			_, err := fx.st.AddSupervisorInput(ctx, call[3])
			return "", err
		}
		return "", nil
	}
	h := fx.handler()
	rec := apiPost(t, h, "/api/v1/message", map[string]string{"text": "hello from the desktop"}, token, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/message = %d:\n%s", rec.Code, rec.Body.String())
	}
	if err := fx.st.DeliverSupervisorInput(context.Background(), 1, false); err != nil {
		t.Fatal(err)
	}
	checkAPIGolden(t, h, "message-delivered", "/api/v1/timeline")
}

func pollCursor(t *testing.T, h http.Handler, path, cursor string) *httptest.ResponseRecorder {
	t.Helper()
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return request(h, "GET", path+sep+"since="+url.QueryEscape(cursor), nil, true)
}

func TestAPIAuthContract(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	testAPIError(t, request(h, "GET", "/api/v1/status", nil, false), http.StatusUnauthorized, "unauthorized")
	wrong := httptest.NewRequest("GET", "/api/v1/status", nil)
	wrong.AddCookie(&http.Cookie{Name: "hand_board", Value: "wrong"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, wrong)
	testAPIError(t, rec, http.StatusUnauthorized, "unauthorized")
	testAPIError(t, request(h, "GET", "/api/v1/status?token="+token, nil, false), http.StatusUnauthorized, "unauthorized")
	method := request(h, "POST", "/api/v1/status", url.Values{"csrf": {token}}, true)
	testAPIError(t, method, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := method.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("405 Allow = %q", got)
	}
	testAPIError(t, request(h, "GET", "/api/v1/nope", nil, true), http.StatusNotFound, "not_found")
	foreign := base64.RawURLEncoding.EncodeToString([]byte("f00000000e0bb\x00" + strconv.FormatUint(42, 16)))
	testAPIError(t, request(h, "GET", "/api/v1/status?since="+url.QueryEscape(foreign), nil, true), http.StatusBadRequest, "bad_cursor")
	env, _ := apiInto[board.APIStatus](t, h, "/api/v1/status")
	encoded, tag, _ := strings.Cut(env.Cursor, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(encoded)
	fleet, _, _ := strings.Cut(string(raw), "\x00")
	forged := base64.RawURLEncoding.EncodeToString([]byte(fleet+"\x0000")) + "." + tag
	testAPIError(t, request(h, "GET", "/api/v1/status?since="+url.QueryEscape(forged), nil, true), http.StatusBadRequest, "bad_cursor")
	_, sum, _ := strings.Cut(string(raw), "\x00")
	n, _ := strconv.ParseUint(sum, 16, 64)
	tampered := base64.RawURLEncoding.EncodeToString([]byte(fleet+"\x00"+strconv.FormatUint(n+1, 16))) + "." + tag
	testAPIError(t, request(h, "GET", "/api/v1/status?since="+url.QueryEscape(tampered), nil, true), http.StatusBadRequest, "bad_cursor")
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := strings.IndexByte(alphabet, tag[len(tag)-1])
	if last < 0 || last+1 >= len(alphabet) {
		t.Fatalf("the tag ends in %q; cannot make a noncanonical variant", tag[len(tag)-1])
	}
	variant := tag[:len(tag)-1] + string(alphabet[last+1])
	loose := encoded + "." + variant
	if got, err := base64.RawURLEncoding.DecodeString(variant); err != nil || base64.RawURLEncoding.EncodeToString(got) == variant {
		t.Fatalf("the variant is not a noncanonical tag: %q", variant)
	}
	testAPIError(t, request(h, "GET", "/api/v1/status?since="+url.QueryEscape(loose), nil, true), http.StatusBadRequest, "bad_cursor")
	head := request(h, "HEAD", "/api/v1/status", nil, true)
	if head.Code != http.StatusOK || head.Header().Get("X-Hand-Cursor") == "" {
		t.Fatalf("HEAD /api/v1/status = %d, cursor %q", head.Code, head.Header().Get("X-Hand-Cursor"))
	}
	head = request(h, "HEAD", "/api/v1/status?since="+url.QueryEscape(head.Header().Get("X-Hand-Cursor")), nil, true)
	if head.Code != http.StatusNotModified {
		t.Fatalf("HEAD with the current cursor = %d", head.Code)
	}

	forwarded := httptest.NewRequest("GET", "/api/v1/status", nil)
	forwarded.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	forwarded.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, forwarded)
	testAPIError(t, rec, http.StatusForbidden, "forbidden")

	funneled := httptest.NewRequest("GET", "/api/v1/status", nil)
	funneled.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	funneled.Header.Set("Tailscale-Funnel-Request", "1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, funneled)
	testAPIError(t, rec, http.StatusForbidden, "forbidden")

	network := board.New(fx.st, token, board.Options{Now: func() time.Time { return frozen }})
	testAPIError(t, request(network, "GET", "/api/v1/status", nil, true), http.StatusForbidden, "forbidden")
}

func TestAPITaskFinishedAtIsPerTask(t *testing.T) {
	clock := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	st, err := state.Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return clock })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddProject(ctx, "hand", handRepo, ""); err != nil {
		t.Fatal(err)
	}
	want := make(map[string]string)
	var ids []int64
	for i := range 4 {
		task, err := st.AddTask(ctx, "hand", fmt.Sprintf("Done %d", i+1), "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Transition(ctx, task.ID, state.StatusActive); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(24 * time.Hour)
		if _, err := st.Transition(ctx, task.ID, state.StatusDone); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
		want[state.TaskRef(task.ID)] = clock.UTC().Format(time.RFC3339Nano)
	}
	h := board.New(st, token, board.Options{Controls: true})
	for _, id := range ids {
		ref := state.TaskRef(id)
		_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/"+ref)
		if got, want := detail.Task.FinishedAt, want[ref]; got != want {
			t.Errorf("task %s finished_at = %q, want %q", ref, got, want)
		}
	}
}

func TestAPIUnknownRefs(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	for _, path := range []string{"/api/v1/task/t999", "/api/v1/attempt/a999", "/api/v1/decision/d999", "/api/v1/report/r999", "/api/v1/task/x1"} {
		body := testAPIError(t, request(h, "GET", path, nil, true), http.StatusNotFound, "not_found")
		if strings.Contains(body.Message, "/") || strings.Contains(body.Message, "\\") {
			t.Fatalf("%s error names a path: %q", path, body.Message)
		}
	}
	env, _ := apiInto[board.APIStatus](t, h, "/api/v1/status")
	testAPIError(t, request(h, "GET", "/api/v1/task/t999?since="+url.QueryEscape(env.Cursor), nil, true), http.StatusNotFound, "not_found")
	testAPIError(t, request(h, "GET", "/api/v1/timeline?before=soon", nil, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, request(h, "GET", "/api/v1/timeline?before=-5", nil, true), http.StatusBadRequest, "bad_request")
}

var apiScreenLeaks = []string{"last_screen", "SECRET-SCREEN-TEXT", "rm -f", "Claude Code will automatically deny", "Trust this folder?", "Esc to cancel", "Tab to amend"}

var apiFieldLeaks = []string{"last_screen", token}

var apiScreenKinds = map[string]bool{
	"attempt.blocked":          true,
	"attempt.limited":          true,
	"supervisor.blocked":       true,
	"supervisor.limited":       true,
	"supervisor.limit_cleared": true,
}

func scanAPIBody(t *testing.T, path, body string) {
	t.Helper()
	for _, secret := range apiFieldLeaks {
		if strings.Contains(body, secret) {
			t.Fatalf("GET %s returns %q:\n%s", path, secret, body)
		}
	}
}

func scanScreenText(t *testing.T, what, detail string) {
	t.Helper()
	for _, secret := range apiScreenLeaks {
		if strings.Contains(detail, secret) {
			t.Fatalf("%s carries screen text %q: %q", what, secret, detail)
		}
	}
}

func withoutScreens(t *testing.T, path, body string) string {
	t.Helper()
	if path != "/api/v1/status" {
		return body
	}
	var env struct{ Data board.APIStatus }
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatal(err)
	}
	for i, n := range env.Data.Needs.Items {
		if n.Kind == "blocked" || n.Kind == "worker" {
			env.Data.Needs.Items[i].Excerpt, env.Data.Needs.Items[i].Title = "", ""
			if n.Keys != nil {
				env.Data.Needs.Items[i].Keys.Options = nil
			}
		}
	}
	out, err := json.Marshal(env.Data)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func apiRaw(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	rec := request(h, "GET", path, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d:\n%s", path, rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	scanAPIBody(t, path, body)
	scanScreenText(t, "GET "+path, withoutScreens(t, path, body))
	return body
}

func TestAPIThroughTheFleetPrefix(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	id := "f00000000e0aa"
	fx.options.Base = "/" + id
	h := fx.handler()
	home := t.TempDir()
	host := board.NewHost(board.HostOptions{
		Loopback: true,
		Resolve:  func(string) (string, error) { return home, nil },
		Open: func(string, string) (http.Handler, io.Closer, error) {
			return h, closer(func() error { return nil }), nil
		},
		List: func() ([]board.FleetLink, error) { return []board.FleetLink{{ID: id, Name: "golden"}}, nil },
	})
	req := httptest.NewRequest("GET", "/"+id+"/api/v1/status", nil)
	req.AddCookie(&http.Cookie{Name: "hand_board_" + id, Value: token})
	rec := httptest.NewRecorder()
	host.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /%s/api/v1/status = %d:\n%s", id, rec.Code, rec.Body.String())
	}
	var env board.APIEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Version != 1 || env.Fleet.ID != id || env.Cursor == "" {
		t.Fatalf("envelope = %+v, %v", env, err)
	}
	req = httptest.NewRequest("GET", "/"+id+"/api/v1/status", nil)
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, req)
	testAPIError(t, rec, http.StatusUnauthorized, "unauthorized")
}

func TestAPIThroughTheFleetPrefixReportsOpenFailuresAsJSON(t *testing.T) {
	id := "f00000000e0aa"
	home := t.TempDir()
	links := func() ([]board.FleetLink, error) { return []board.FleetLink{{ID: id, Name: "golden"}}, nil }
	host := board.NewHost(board.HostOptions{
		Loopback: true,
		Resolve:  func(string) (string, error) { return home, nil },
		Open: func(string, string) (http.Handler, io.Closer, error) {
			return nil, nil, errors.New("cannot open /very/long/path/hand.db")
		},
		List:  links,
		Valid: func(string, string) bool { return true },
	})
	anon := httptest.NewRequest("GET", "/"+id+"/api/v1/status", nil)
	rec := httptest.NewRecorder()
	host.ServeHTTP(rec, anon)
	testAPIError(t, rec, http.StatusUnauthorized, "unauthorized")
	req := httptest.NewRequest("GET", "/"+id+"/api/v1/status", nil)
	req.AddCookie(&http.Cookie{Name: "hand_board_" + id, Value: token})
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, req)
	body := testAPIError(t, rec, http.StatusInternalServerError, "internal")
	if strings.Contains(body.Message, "/very/long") {
		t.Fatalf("open failure names a path: %q", body.Message)
	}
	missing := board.NewHost(board.HostOptions{
		Loopback: true,
		Resolve:  func(string) (string, error) { return home, nil },
		Open: func(string, string) (http.Handler, io.Closer, error) {
			return nil, nil, state.ErrNotFound
		},
		List:  links,
		Valid: func(string, string) bool { return true },
	})
	req = httptest.NewRequest("GET", "/"+id+"/api/v1/status", nil)
	req.AddCookie(&http.Cookie{Name: "hand_board_" + id, Value: token})
	rec = httptest.NewRecorder()
	missing.ServeHTTP(rec, req)
	testAPIError(t, rec, http.StatusNotFound, "not_found")
}

func sceneHandler(t *testing.T, sc scene) (*fixture, http.Handler) {
	t.Helper()
	codex := t.TempDir()
	_ = os.WriteFile(filepath.Join(codex, "models_cache.json"), []byte(`{"models":[{"slug":"gpt-6-luna","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"high"}]},{"slug":"gpt-6","supported_reasoning_levels":[{"effort":"medium"},{"effort":"high"},{"effort":"xhigh"}]}]}`), 0o644)
	policy, _ := json.Marshal(harness.StarterPolicy)
	fx := newFixture(t)
	fx.st = openNow(t, sc.id)
	fx.options.Harness.CodexHome = codex
	fx.options.Home = sceneHome(t, sc.id)
	fx.options.Base = ""
	fx.options.Tick = 2 * time.Second
	fx.options.Now = func() time.Time { return frozen }
	fx.options.Controls = sc.name != "network"
	_ = os.WriteFile(filepath.Join(fx.options.Home, harness.PolicyFile), policy, 0o644)
	sc.build(t, fx)
	if _, err := fx.st.RenameFleet(context.Background(), sc.name); err != nil {
		t.Fatal(err)
	}
	return fx, fx.handler()
}

func TestAPIAttemptHasNoApproveOrAccess(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	body := apiRaw(t, fx.handler(), "/api/v1/attempt/a1")
	if strings.Contains(body, `"approve"`) || strings.Contains(body, `"access"`) {
		t.Fatalf("attempt JSON carries approve or access:\n%s", body)
	}
}

func goldenData(t *testing.T, name string) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "api", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Data == nil {
		t.Fatalf("%s is not an envelope: %v", name, err)
	}
	return env.Data
}

var (
	kotlinSerialName = regexp.MustCompile(`@SerialName\("([^"]+)"\)`)
	kotlinValName    = regexp.MustCompile(`\bval\s+([A-Za-z_][A-Za-z0-9_]*)`)
)

func kotlinParams(t *testing.T, class string) []string {
	t.Helper()
	return kotlinParamsIn(t, "Status.kt", "data class "+class+"(")
}

func kotlinParamsIn(t *testing.T, file, head string) []string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "android", "src-tauri", "gen", "android", "app", "src", "main", "java", "io", "github", "atqamz", "handcompanion", file))
	if err != nil {
		t.Fatal(err)
	}
	at := strings.Index(string(src), head)
	if at < 0 {
		t.Fatalf("%s has no %s", file, head)
	}
	rest, depth, start := string(src)[at+len(head):], 1, 0
	var out []string
	for i, r := range rest {
		switch r {
		case '(', '<', '[':
			depth++
		case ')', '>', ']':
			depth--
			if depth == 0 {
				return append(out, rest[start:i])
			}
		case ',':
			if depth == 1 {
				out, start = append(out, rest[start:i]), i+1
			}
		}
	}
	t.Fatalf("%s's %s has no closing paren", file, head)
	return nil
}

func phoneRequired(t *testing.T, class string) []string {
	t.Helper()
	var out []string
	for _, param := range kotlinParams(t, class) {
		param = strings.TrimSpace(param)
		if param == "" || strings.Contains(param, " = ") {
			continue
		}
		if m := kotlinSerialName.FindStringSubmatch(param); m != nil {
			out = append(out, m[1])
		} else if m := kotlinValName.FindStringSubmatch(param); m != nil {
			out = append(out, m[1])
		} else {
			t.Fatalf("%s parameter %q names no field", class, param)
		}
	}
	return out
}

func TestThePhoneDecodesTheNewAnswersWithoutAChange(t *testing.T) {
	status := phoneRequired(t, "Status")
	if !slices.Contains(status, "agent_state") || !slices.Contains(status, "compactions") || slices.Contains(status, "supervisor") {
		t.Fatalf("Status.kt's required keys = %q", status)
	}
	supervisor := phoneRequired(t, "Supervisor")
	if !slices.Contains(supervisor, "ref") || slices.Contains(supervisor, "keys") {
		t.Fatalf("Status.kt's required supervisor keys = %q", supervisor)
	}
	for _, name := range []string{"supervisor-started-with-choice", "supervisor-switched"} {
		data := goldenData(t, name)
		for _, k := range status {
			if _, ok := data[k]; !ok {
				t.Fatalf("%s: the phone's Status has no %s", name, k)
			}
		}
		var sup map[string]json.RawMessage
		if err := json.Unmarshal(data["supervisor"], &sup); err != nil {
			t.Fatalf("%s: supervisor is not one object: %v", name, err)
		}
		for _, k := range supervisor {
			if _, ok := sup[k]; !ok {
				t.Fatalf("%s: the phone's Supervisor has no %s", name, k)
			}
		}
	}
	for _, name := range []string{"models", "models-refreshed"} {
		data := goldenData(t, name)
		if _, ok := data["harnesses"]; !ok {
			t.Fatalf("%s carries no harnesses", name)
		}
		for _, k := range append([]string{"supervisor"}, status...) {
			if _, ok := data[k]; ok {
				t.Fatalf("%s carries a Status field, %s, so a phone would read it as one", name, k)
			}
		}
	}
}
