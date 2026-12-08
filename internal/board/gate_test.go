package board_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
)

var (
	gatedGets  = []string{"/", "/supervisor", "/events", "/inbox/notes", "/doc/a.md", "/task/t1", "/attempt/a1", "/tasks", "/ref/t1", "/decision/d1", "/pair", "/nope"}
	gatedPosts = []string{"/supervisor/start", "/supervisor/resume", "/supervisor/stop", "/supervisor/interrupt", "/supervisor/force", "/supervisor/keys", "/supervisor/send", "/supervisor/image", "/supervisor/switch", "/attempt/a1/keys", "/models/refresh", "/decision/d1/answer", "/report/r1/ack", "/pair"}
	keptGets   = []string{"/api/v1/status", "/api/v1/tasks", "/alerts/feed?after=0", "/proof?nonce=x"}
)

func gateBoard(t *testing.T) http.Handler {
	t.Helper()
	st := open(t)
	seed(t, st)
	return board.New(st, token, board.Options{Controls: true, Control: func(context.Context, ...string) (string, error) { return "", nil }})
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
	contains(t, what, body, "Web pages off", "<code>hand open</code>", "<code>hand attach</code>")
	lacks(t, what, body, "<script", "<style", " style=", "onclick=", "<form", "<link", "HAND_WEB", "--web")
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("%s CSP = %q", what, csp)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s Cache-Control = %q", what, rec.Header().Get("Cache-Control"))
	}
}

func isGone(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusGone || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || !strings.Contains(rec.Body.String(), "no web pages") || strings.Contains(rec.Body.String(), "<") {
		t.Fatalf("%s = %d %q %q, want 410 text", what, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestWithThePagesOffANavigationGetsTheLandingPage(t *testing.T) {
	h := gateBoard(t)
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
	h := gateBoard(t)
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

func TestTheNativeRoutesAnswerWithTheLandingPageOnEveryOtherRoute(t *testing.T) {
	h := gateBoard(t)
	for _, p := range keptGets {
		for _, header := range []map[string]string{navigate, {"Sec-Fetch-Mode": "cors"}, nil} {
			got := ask(h, "GET", p, header, true)
			if got.Code != http.StatusOK || strings.Contains(got.Body.String(), "Web pages off") || strings.Contains(got.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("GET %s = %d %q:\n%s", p, got.Code, got.Header().Get("Content-Type"), got.Body.String())
			}
		}
	}
	if rec := ask(h, "POST", "/api/v1/supervisor/resume", nil, true); rec.Code == http.StatusGone || rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "Web pages off") {
		t.Fatalf("API POST = %d", rec.Code)
	}
}

func TestTheHostGateTurnsOffTheFleetsIndexAndEveryFleetPage(t *testing.T) {
	f := newFakeFleets()
	h := board.NewHost(board.HostOptions{Loopback: true, Resolve: f.resolve, Open: f.open, List: func() ([]board.FleetLink, error) {
		return []board.FleetLink{{ID: fleetA, Name: "work"}}, nil
	}})
	for _, p := range []string{"/", "/" + fleetA + "/", "/" + fleetA + "/tasks", "/" + fleetA + "/pair", "/nope/", "/nope/tasks", "/static/board.css"} {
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
	if rec := ask(h, "GET", "/sw.js", navigate, false); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "Web pages off") {
		t.Fatalf("GET /sw.js = %d", rec.Code)
	}
	if rec := ask(h, "GET", "/static/board.css", navigate, false); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Web pages off") {
		t.Fatalf("GET /static/board.css = %d, want the landing page", rec.Code)
	}
	if rec := ask(h, "GET", "/nope/api/v1/status", nil, false); rec.Code != http.StatusNotFound || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("an API path of an unknown fleet = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestAProxiedStaticPathAnswersWhatEveryOtherPagePathAnswers(t *testing.T) {
	f := newFakeFleets()
	h := board.NewHost(board.HostOptions{Loopback: true, Resolve: f.resolve, Open: f.open, List: func() ([]board.FleetLink, error) { return nil, nil }})
	proxied := map[string]string{"Tailscale-Funnel-Request": "?1", "Sec-Fetch-Mode": "navigate"}
	want := ask(h, "GET", "/"+fleetA+"/tasks", proxied, false)
	if want.Code != http.StatusForbidden {
		t.Fatalf("a proxied page path = %d, want 403", want.Code)
	}
	for _, p := range []string{"/static/board.css", "/static/x"} {
		got := ask(h, "GET", p, proxied, false)
		if got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Fatalf("a proxied GET %s = %d %q, want %d %q", p, got.Code, got.Body.String(), want.Code, want.Body.String())
		}
	}
}
