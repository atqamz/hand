package board_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
)

const nameMarker = "zq7xmarker"

type unauthenticated struct {
	what, method, path string
	form               url.Values
	cookies            []*http.Cookie
	headers            map[string]string
	status             int
}

func wholeResponse(rec *httptest.ResponseRecorder) string {
	var all strings.Builder
	all.WriteString(rec.Body.String())
	for k, vs := range rec.Result().Header {
		all.WriteString("\n" + k + ": " + strings.Join(vs, "\n"))
	}
	return all.String()
}

func neutralRequests(prefix string, f railFleet, forged string, cookies map[string]*http.Cookie) []unauthenticated {
	op := serving()
	funnel := map[string]string{"Tailscale-Funnel-Request": "?1", "X-Forwarded-For": "203.0.113.9"}
	nav := map[string]string{"Accept": "text/html"}
	navOp := map[string]string{"Accept": "text/html", "X-Forwarded-For": "100.64.0.7", "X-Forwarded-Proto": "https"}
	return []unauthenticated{
		{"a page", "GET", prefix + "/", nil, nil, nav, 200},
		{"a page through serve", "GET", prefix + "/", nil, nil, navOp, 200},
		{"an unknown page", "GET", prefix + "/nope", nil, nil, navOp, 200},
		{"a page with a token link", "GET", prefix + "/?token=[redacted:url-token]", nil, nil, nav, 200},
		{"no cookie", "GET", prefix + "/alerts/feed?after=0&wait=0", nil, nil, nil, 403},
		{"no cookie through serve", "GET", prefix + "/alerts/feed?after=0&wait=0", nil, nil, op, 403},
		{"the API with no cookie", "GET", prefix + "/api/v1/status", nil, nil, op, 403},
		{"the event stream with no cookie", "GET", prefix + "/api/v1/events", nil, nil, op, 403},
		{"a revoked phone", "GET", prefix + "/alerts/feed?after=0&wait=0", nil, []*http.Cookie{cookies["revoked"]}, op, 403},
		{"a lapsed phone", "GET", prefix + "/alerts/feed?after=0&wait=0", nil, []*http.Cookie{cookies["lapsed"]}, op, 403},
		{"a Companion reaching the board another way", "GET", prefix + "/api/v1/status", nil, []*http.Cookie{cookies["live"]}, nil, 403},
		{"a forged phone cookie", "GET", prefix + "/alerts/feed?after=0&wait=0", nil, []*http.Cookie{{Name: "__Host-hand_phone" + strings.ReplaceAll(prefix, "/", "_"), Value: forged}}, op, 403},
		{"funnel", "GET", prefix + "/alerts/feed?after=0&wait=0", nil, []*http.Cookie{cookies["live"]}, funnel, 403},
		{"funnel on a page", "GET", prefix + "/", nil, nil, funnel, 403},
	}
}

func TestNoPageWithoutASessionNamesTheFleet(t *testing.T) {
	p := newCompanionHost(t, true, nameMarker, "bravo")
	f := p.fleets[0]
	op := serving()
	old := p.pair(f, op)
	p.advance(91 * 24 * time.Hour)
	live, gone := p.pair(f, op), p.pair(f, op)
	p.revoke(f, gone)
	cookies := map[string]*http.Cookie{"lapsed": old, "live": live, "revoked": gone}
	forged := "1." + strings.Repeat("a", 64)

	direct := board.New(f.st, f.token, board.Options{Now: p.clock})
	for _, where := range []struct {
		name   string
		prefix string
		serve  func(*http.Request) *httptest.ResponseRecorder
	}{
		{"host", "/" + f.id, func(r *http.Request) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			p.h.ServeHTTP(rec, r)
			return rec
		}},
		{"board", "", func(r *http.Request) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			direct.ServeHTTP(rec, r)
			return rec
		}},
	} {
		for _, c := range neutralRequests(where.prefix, f, forged, cookies) {
			var req *http.Request
			if c.form != nil {
				req = httptest.NewRequest(c.method, c.path, strings.NewReader(c.form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			} else {
				req = httptest.NewRequest(c.method, c.path, nil)
			}
			for _, k := range c.cookies {
				if where.prefix == "" && k.Name != "" {
					k = &http.Cookie{Name: "__Host-hand_phone", Value: k.Value}
				}
				req.AddCookie(k)
			}
			for k, v := range c.headers {
				req.Header.Set(k, v)
			}
			rec := where.serve(req)
			what := where.name + ": " + c.what
			if rec.Code != c.status && !(where.name == "host" && c.what == "a Companion reaching the board another way" && rec.Code == http.StatusUnauthorized) {
				t.Fatalf("%s = %d, want %d:\n%s", what, rec.Code, c.status, rec.Body.String())
			}
			lacks(t, what, wholeResponse(rec), retiredMarkers...)
			if strings.Contains(wholeResponse(rec), nameMarker) {
				t.Fatalf("%s names the fleet:\n%s", what, wholeResponse(rec))
			}
			body := rec.Body.String()
			lacks(t, what, body, `class="ref fleet-id"`, "bravo")
		}
	}
}
