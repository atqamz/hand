package board_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
)

var (
	gatedGets  = []string{"/", "/supervisor", "/supervisor/log", "/events", "/inbox/notes", "/doc/a.md", "/task/t1", "/attempt/a1", "/tasks", "/ref/t1", "/decision/d1", "/connect", "/alerts", "/pair", "/nope"}
	gatedPosts = []string{"/supervisor/start", "/supervisor/resume", "/supervisor/stop", "/supervisor/interrupt", "/supervisor/force", "/supervisor/keys", "/supervisor/send", "/supervisor/image", "/supervisor/switch", "/attempt/a1/keys", "/models/refresh", "/decision/d1/answer", "/report/r1/ack", "/connect/code", "/connect/app", "/connect/revoke", "/connect/revoke/in", "/connect/revoke/everywhere", "/pair"}
	keptGets   = []string{"/api/v1/status", "/api/v1/tasks", "/alerts/feed?after=0", "/proof?nonce=x"}
	stylesheet = regexp.MustCompile(`href="(/static/[^"]+\.css)"`)
)

func gateBoard(t *testing.T, noPages bool) http.Handler {
	t.Helper()
	st := open(t)
	seed(t, st)
	return board.New(st, token, board.Options{NoPages: noPages, Controls: true, Control: func(context.Context, ...string) (string, error) { return "", nil }})
}

func ask(h http.Handler, method, path string, header map[string]string, cookie bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(url.Values{"csrf": {token}}.Encode()))
	if method == "POST" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if cookie {
		req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var navigate = map[string]string{"Sec-Fetch-Mode": "navigate", "Accept": "text/html"}

func isLanding(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("%s = %d %q, want the landing page:\n%s", what, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	body := rec.Body.String()
	contains(t, what, body, "web pages off", "<code>hand open</code>", "<code>hand attach</code>", "<code>HAND_WEB=1</code>", "<code>--web</code>", "<code>Environment=HAND_WEB=1</code>", "secondhand-board.service")
	lacks(t, what, body, "<script", "<style", " style=", "onclick=", "<form")
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("%s CSP = %q", what, csp)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s Cache-Control = %q", what, rec.Header().Get("Cache-Control"))
	}
}

func isGone(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusGone || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || !strings.Contains(rec.Body.String(), "HAND_WEB=1") || strings.Contains(rec.Body.String(), "<") {
		t.Fatalf("%s = %d %q %q, want 410 text", what, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestWithThePagesOffANavigationGetsTheLandingPage(t *testing.T) {
	h := gateBoard(t, true)
	for _, p := range gatedGets {
		for _, cookie := range []bool{true, false} {
			isLanding(t, "GET "+p, ask(h, "GET", p, navigate, cookie))
		}
		isLanding(t, "old webview GET "+p, ask(h, "GET", p, map[string]string{"Accept": "text/html,*/*;q=0.8"}, true))
	}
	rec := ask(h, "GET", "/?token="+token+"&keep=1", navigate, false)
	isLanding(t, "GET /?token=", rec)
	if rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Location") != "" {
		t.Fatalf("the token link set a cookie or redirected: %v", rec.Header())
	}
	if rec := ask(h, "HEAD", "/", navigate, true); rec.Code != http.StatusOK {
		t.Fatalf("HEAD / = %d", rec.Code)
	}
}

func TestWithThePagesOffEverythingElseGets410(t *testing.T) {
	h := gateBoard(t, true)
	fetches := []map[string]string{{"Sec-Fetch-Mode": "cors", "Accept": "text/html"}, {"Sec-Fetch-Mode": "same-origin"}, {"Accept": "application/json"}, {"Accept": "*/*"}, nil}
	for _, p := range gatedGets {
		for _, header := range fetches {
			isGone(t, "GET "+p, ask(h, "GET", p, header, true))
		}
	}
	for _, p := range gatedPosts {
		isGone(t, "POST "+p, ask(h, "POST", p, nil, true))
		isGone(t, "POST "+p, ask(h, "POST", p, navigate, false))
	}
}

func TestWithThePagesOnTheGatedRoutesServeTheirPages(t *testing.T) {
	h := gateBoard(t, false)
	for path, want := range map[string]string{"/": `data-page="fleet"`, "/tasks": `data-page="tasks"`, "/task/t1": `data-page="task"`, "/connect": `data-page="connect"`, "/alerts": `data-page="alerts"`} {
		for _, header := range []map[string]string{navigate, nil} {
			rec := ask(h, "GET", path, header, true)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) || strings.Contains(rec.Body.String(), "web pages off") {
				t.Fatalf("GET %s = %d:\n%s", path, rec.Code, rec.Body.String())
			}
		}
	}
	if rec := ask(h, "POST", "/supervisor/resume", nil, true); rec.Code == http.StatusGone {
		t.Fatalf("POST /supervisor/resume = %d with the pages on", rec.Code)
	}
	if rec := ask(h, "GET", "/?token="+token, navigate, false); rec.Code != http.StatusSeeOther {
		t.Fatalf("token link = %d with the pages on", rec.Code)
	}
}

func TestTheNativeRoutesAnswerWithThePagesOffAndOn(t *testing.T) {
	on, off := gateBoard(t, false), gateBoard(t, true)
	css := stylesheet.FindStringSubmatch(ask(off, "GET", "/", navigate, true).Body.String())
	if css == nil {
		t.Fatal("the landing page links no stylesheet")
	}
	for _, p := range append([]string{css[1]}, keptGets...) {
		for _, header := range []map[string]string{navigate, {"Sec-Fetch-Mode": "cors"}, nil} {
			want := ask(on, "GET", p, header, true)
			if want.Code != http.StatusOK {
				t.Fatalf("GET %s with the pages on = %d:\n%s", p, want.Code, want.Body.String())
			}
			got := ask(off, "GET", p, header, true)
			if got.Code != http.StatusOK || got.Header().Get("Content-Type") != want.Header().Get("Content-Type") || strings.Contains(got.Body.String(), "web pages off") {
				t.Fatalf("GET %s with the pages off = %d %q, want %d %q", p, got.Code, got.Header().Get("Content-Type"), want.Code, want.Header().Get("Content-Type"))
			}
		}
	}
	if rec := ask(off, "POST", "/api/v1/supervisor/resume", nil, true); rec.Code == http.StatusGone || rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "web pages off") {
		t.Fatalf("API POST with the pages off = %d", rec.Code)
	}
}

func TestTheHostGateTurnsOffTheFleetsIndexAndEveryFleetPage(t *testing.T) {
	f := newFakeFleets()
	h := board.NewHost(board.HostOptions{NoPages: true, Loopback: true, Resolve: f.resolve, Open: f.open, List: func() ([]board.FleetLink, error) {
		return []board.FleetLink{{ID: fleetA, Name: "work"}}, nil
	}})
	for _, p := range []string{"/", "/" + fleetA + "/", "/" + fleetA + "/tasks", "/" + fleetA + "/pair", "/nope/", "/nope/tasks"} {
		isLanding(t, "GET "+p, ask(h, "GET", p, navigate, false))
		isGone(t, "fetch "+p, ask(h, "GET", p, map[string]string{"Sec-Fetch-Mode": "cors"}, false))
	}
	isGone(t, "POST fleet page", ask(h, "POST", "/"+fleetA+"/supervisor/stop", nil, false))
	if opened, _ := f.seen(); len(opened) != 0 {
		t.Fatalf("a gated page opened fleets %v", opened)
	}
	for _, p := range []string{"/" + fleetA + "/proof?nonce=x", "/" + fleetA + "/alerts/feed?after=0", "/" + fleetA + "/api/v1/status"} {
		rec := ask(h, "GET", p, navigate, false)
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), fleetA+" /homes/a /") {
			t.Fatalf("GET %s = %d %q, want the fleet's own answer", p, rec.Code, rec.Body.String())
		}
	}
	for _, p := range []string{"/api/v1/fleets", "/api/v1/meta"} {
		rec := ask(h, "GET", p, navigate, false)
		if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("GET %s = %d %q, want the API's own refusal", p, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	css := stylesheet.FindStringSubmatch(ask(h, "GET", "/", navigate, false).Body.String())
	if css == nil {
		t.Fatal("the landing page links no stylesheet")
	}
	for _, p := range []string{"/sw.js", css[1]} {
		if rec := ask(h, "GET", p, navigate, false); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "web pages off") {
			t.Fatalf("GET %s = %d", p, rec.Code)
		}
	}
	if rec := ask(h, "GET", "/nope/api/v1/status", nil, false); rec.Code != http.StatusNotFound || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("an API path of an unknown fleet = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestTheHostServesItsPagesByDefault(t *testing.T) {
	f := newFakeFleets()
	h := f.host(true)
	rec := ask(h, "GET", "/", navigate, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `class="fleets"`) || strings.Contains(rec.Body.String(), "web pages off") {
		t.Fatalf("GET / = %d:\n%s", rec.Code, rec.Body.String())
	}
	if rec := ask(h, "GET", "/nope/", nil, false); rec.Code != http.StatusNotFound {
		t.Fatalf("GET /nope/ = %d", rec.Code)
	}
}
