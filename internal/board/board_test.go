package board_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

var handRepo, _ = filepath.Abs("/home/me/hand")

const token = "0123456789abcdef0123456789abcdef"

func open(t *testing.T) *state.Store {
	t.Helper()
	st, err := state.Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateFleet(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestPagesNameTheFleet(t *testing.T) {
	body := request(board.New(open(t), token, board.Options{}), "GET", "/", nil, true).Body.String()
	if !strings.Contains(body, "<title>board · test</title>") || !strings.Contains(body, `<h1 class="fleet-name" title="test">test</h1>`) {
		t.Fatalf("index does not name the fleet:\n%s", body)
	}
}

func seed(t *testing.T, st *state.Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := st.AddProject(ctx, "hand", handRepo, "")
	must(err)
	one, err := st.AddTask(ctx, "hand", "Fix login", "users can log in again")
	must(err)
	_, err = st.Transition(ctx, one.ID, state.StatusActive)
	must(err)
	_, err = st.SetPlan(ctx, one.ID, "1. reproduce\n2. fix the cookie")
	must(err)
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: one.ID, Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}}, "/w")
	must(err)
	_, err = st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"})
	must(err)
	_, err = st.AddReport(ctx, a.ID, state.ReportDone, "Cookie fixed\nPR: https://github.com/atqamz/hand/pull/42")
	must(err)
	_, err = st.Ask(ctx, one.ID, "Keep the old cookie name?")
	must(err)
	_, err = st.AddTask(ctx, "hand", "Write docs", "")
	must(err)
	three, err := st.AddTask(ctx, "hand", "Old chore", "")
	must(err)
	_, err = st.Transition(ctx, three.ID, state.StatusAbandoned)
	must(err)
}

func request(h http.Handler, method, path string, form url.Values, cookie bool) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie {
		req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBoardNeedsTheToken(t *testing.T) {
	h := board.New(open(t), token, board.Options{})
	if rec := request(h, "GET", "/", nil, false); rec.Code != http.StatusForbidden {
		t.Fatalf("no token = %d", rec.Code)
	}
	if rec := request(h, "GET", "/?token=wrong", nil, false); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong token = %d", rec.Code)
	}
	rec := request(h, "GET", "/?token="+token+"&all=1", nil, false)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?all=1" {
		t.Fatalf("token login = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	c := rec.Result().Cookies()
	if len(c) != 1 || c[0].Name != "hand_board" || c[0].Value != token || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie = %+v", c)
	}
	ok := request(h, "GET", "/", nil, true)
	if ok.Code != http.StatusOK || !strings.Contains(ok.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("with cookie = %d, csp %q", ok.Code, ok.Header().Get("Content-Security-Policy"))
	}
}

func TestLoginCookieLifetime(t *testing.T) {
	for _, tc := range []struct {
		name    string
		o       board.Options
		query   string
		headers map[string]string
		maxAge  int
	}{
		{"keep on loopback", board.Options{Controls: true}, "&keep=1", nil, 34560000},
		{"no keep", board.Options{Controls: true}, "", nil, 0},
		{"keep other value", board.Options{Controls: true}, "&keep=0", nil, 0},
		{"keep and x-forwarded-for", board.Options{Controls: true}, "&keep=1", map[string]string{"X-Forwarded-For": "100.64.0.2"}, 0},
		{"keep and forwarded", board.Options{Controls: true}, "&keep=1", map[string]string{"Forwarded": "for=100.64.0.2"}, 0},
		{"keep on network address", board.Options{}, "&keep=1", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/?token="+token+tc.query, nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			board.New(open(t), token, tc.o).ServeHTTP(rec, req)
			if loc := rec.Header().Get("Location"); loc != "/" {
				t.Fatalf("location = %q", loc)
			}
			c := rec.Result().Cookies()
			if len(c) != 1 || c[0].Name != "hand_board" || c[0].MaxAge != tc.maxAge || c[0].Path != "/" || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode {
				t.Fatalf("cookie = %+v", c)
			}
		})
	}
}

func TestIndexShowsOneCheckPerOpenTask(t *testing.T) {
	st := open(t)
	seed(t, st)
	h := board.New(st, token, board.Options{})
	rec := request(h, "GET", "/", nil, true)
	body := rec.Body.String()
	for _, want := range []string{
		"Fix login", `a1 <span class="model">claude sonnet</span></span><span class="meta"> · running</span>`,
		"r1", "Cookie fixed", `href="https://github.com/atqamz/hand/pull/42"`,
		"Keep the old cookie name?", `href="/decision/d1"`, "Write docs",
		`action="/report/r1/ack"`, `name="csrf" value="` + token + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("index missing %q:\n%s", want, body)
		}
	}
	for _, want := range []string{"Old chore", "Finished", `href="/tasks">Browse finished tasks (1)`} {
		if !strings.Contains(body, want) {
			t.Fatalf("rail lacks %q", want)
		}
	}
	if all := request(h, "GET", "/?all=1", nil, true).Body.String(); !strings.Contains(all, "Old chore") {
		t.Fatal("?all=1 hides the abandoned task")
	}
}

func TestBoardEscapesUserText(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	_, _ = st.AddTask(ctx, "hand", "<script>alert(1)</script>", `"><img src=x onerror=alert(2)>`)
	body := request(board.New(st, token, board.Options{}), "GET", "/", nil, true).Body.String()
	if strings.Contains(body, "<script>alert") || strings.Contains(body, "<img src=x") || !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("user text not escaped:\n%s", body)
	}
}

func TestTaskPageShowsPlanReportsAndEvents(t *testing.T) {
	st := open(t)
	seed(t, st)
	h := board.New(st, token, board.Options{})
	body := request(h, "GET", "/task/t1", nil, true).Body.String()
	for _, want := range []string{"<ol><li>reproduce</li><li>fix the cookie</li></ol>", `PR: <a href="https://github.com/atqamz/hand/pull/42"`, "attempt reported", "decision asked"} {
		if !strings.Contains(body, want) {
			t.Fatalf("task page missing %q:\n%s", want, body)
		}
	}
	if rec := request(h, "GET", "/task/t99", nil, true); rec.Code != http.StatusNotFound {
		t.Fatalf("missing task = %d", rec.Code)
	}
	if rec := request(h, "GET", "/task/nope", nil, true); rec.Code != http.StatusNotFound {
		t.Fatalf("bad id = %d", rec.Code)
	}
}

func TestAReportWithoutAnAttemptNamesNoAttempt(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	if _, err := st.AddProject(ctx, "hand", handRepo, ""); err != nil {
		t.Fatal(err)
	}
	task, err := st.AddTask(ctx, "hand", "Paperwork", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTaskReport(ctx, task.ID, state.ReportDone, "Drafted"); err != nil {
		t.Fatal(err)
	}
	h := board.New(st, token, board.Options{})
	for _, path := range []string{"/task/" + state.TaskRef(task.ID), "/"} {
		body := request(h, "GET", path, nil, true).Body.String()
		if !strings.Contains(body, "Drafted") {
			t.Fatalf("%s does not show the report:\n%s", path, body)
		}
		for _, bad := range []string{"/attempt/a0", ">a0<", "a0 · done", `<span class="meta">from `} {
			if strings.Contains(body, bad) {
				t.Fatalf("%s names an attempt that does not exist (%q):\n%s", path, bad, body)
			}
		}
	}
}

func TestTaskPageCanAckEveryUnreadReport(t *testing.T) {
	st := open(t)
	seed(t, st)
	if _, err := st.AddReport(context.Background(), 1, state.ReportProgress, "halfway"); err != nil {
		t.Fatal(err)
	}
	body := request(board.New(st, token, board.Options{}), "GET", "/task/t1", nil, true).Body.String()
	if !strings.Contains(body, `action="/report/r1/ack"`) || !strings.Contains(body, `action="/report/r2/ack"`) {
		t.Fatalf("task page cannot ack every unread report:\n%s", body)
	}
}

func TestTaskPageSaysWhenHistoryIsCut(t *testing.T) {
	st := open(t)
	seed(t, st)
	ctx := context.Background()
	for i := range 55 {
		if _, err := st.AddReport(ctx, 1, state.ReportProgress, "step "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	body := request(board.New(st, token, board.Options{}), "GET", "/task/t1", nil, true).Body.String()
	for _, want := range []string{"Older reports are not shown", "Only the latest 50 events are shown"} {
		if !strings.Contains(body, want) {
			t.Fatalf("task page missing %q", want)
		}
	}
}

func TestIndexSaysWhenTasksAreHidden(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for range 501 {
		if _, err := st.AddTask(ctx, "hand", "Chore", ""); err != nil {
			t.Fatal(err)
		}
	}
	h := board.New(st, token, board.Options{})
	if body := request(h, "GET", "/", nil, true).Body.String(); !strings.Contains(body, "1 more task is not shown") {
		t.Fatal("index does not say that tasks are hidden")
	}
	if all := request(h, "GET", "/?all=1", nil, true).Body.String(); !strings.Contains(all, "--status inbox,active,done,abandoned") {
		t.Fatal("?all=1 hint does not include every status")
	}
}

func TestIndexShowsActiveTasksBeforeOldInboxTasks(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for range 500 {
		if _, err := st.AddTask(ctx, "hand", "Old inbox chore", ""); err != nil {
			t.Fatal(err)
		}
	}
	late, _ := st.AddTask(ctx, "hand", "Urgent active work", "")
	_, _ = st.Transition(ctx, late.ID, state.StatusActive)
	if body := request(board.New(st, token, board.Options{}), "GET", "/", nil, true).Body.String(); !strings.Contains(body, "Urgent active work") {
		t.Fatal("a newer active task was pushed out by older inbox tasks")
	}
}

func TestTaskPageCanAckOlderUnreadReports(t *testing.T) {
	st := open(t)
	seed(t, st)
	ctx := context.Background()
	for i := range 55 {
		if _, err := st.AddReport(ctx, 1, state.ReportProgress, "step "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if body := request(board.New(st, token, board.Options{}), "GET", "/task/t1", nil, true).Body.String(); !strings.Contains(body, `action="/report/r1/ack"`) {
		t.Fatal("an unread report older than the history window cannot be acknowledged")
	}
}

func TestScrubKeepsOnlyTheBaseOfAPath(t *testing.T) {
	for in, want := range map[string]string{
		"open /home/me/.codex/models_cache.json: denied":     "open models_cache.json: denied",
		`open D:\a\_temp\x\.codex\models_cache.json: denied`: "open models_cache.json: denied",
		"open D:/a/_temp/x/.codex/models_cache.json: denied": "open models_cache.json: denied",
		`open \\host\share\x\models_cache.json: denied`:      "open models_cache.json: denied",
		`dial \\?\C:\secret\dir\luvus.sock: refused`:         "dial luvus.sock: refused",
		`open C:\Program Files\x\secret.txt: denied`:         "open secret.txt: denied",
		`rename D:\a\x D:\a\y: Access is denied.`:            "rename x y: Access is denied.",
	} {
		if got := board.Scrub(in); got != want {
			t.Fatalf("Scrub(%q) = %q, want %q", in, got, want)
		}
	}
}
