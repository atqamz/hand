package board

import (
	"net/http/httptest"
	"testing"
)

func TestNavigationIsDecidedByTheFetchHeadersThenAccept(t *testing.T) {
	cases := []struct {
		name   string
		method string
		header map[string]string
		want   bool
	}{
		{"browser navigation", "GET", map[string]string{"Sec-Fetch-Mode": "navigate", "Accept": "text/html"}, true},
		{"navigation without accept", "GET", map[string]string{"Sec-Fetch-Mode": "navigate"}, true},
		{"head navigation", "HEAD", map[string]string{"Sec-Fetch-Mode": "navigate"}, true},
		{"fetch", "GET", map[string]string{"Sec-Fetch-Mode": "cors", "Accept": "*/*"}, false},
		{"fetch that asks for html", "GET", map[string]string{"Sec-Fetch-Mode": "cors", "Accept": "text/html"}, false},
		{"same-origin fetch", "GET", map[string]string{"Sec-Fetch-Mode": "same-origin", "Accept": "text/html"}, false},
		{"no-cors subresource", "GET", map[string]string{"Sec-Fetch-Mode": "no-cors", "Accept": "text/html"}, false},
		{"websocket", "GET", map[string]string{"Sec-Fetch-Mode": "websocket"}, false},
		{"form post navigation", "POST", map[string]string{"Sec-Fetch-Mode": "navigate", "Accept": "text/html"}, false},
		{"old webview", "GET", map[string]string{"Accept": "text/html,application/xhtml+xml,*/*;q=0.8"}, true},
		{"old webview head", "HEAD", map[string]string{"Accept": "text/html"}, true},
		{"old webview post", "POST", map[string]string{"Accept": "text/html"}, false},
		{"curl", "GET", map[string]string{"Accept": "*/*"}, false},
		{"json client", "GET", map[string]string{"Accept": "application/json"}, false},
		{"bare request", "GET", nil, false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "/", nil)
		for k, v := range c.header {
			r.Header.Set(k, v)
		}
		if got := navigation(r); got != c.want {
			t.Errorf("%s: navigation = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOnlyTheNativeRoutesStayOutOfThePageGate(t *testing.T) {
	for path, want := range map[string]bool{
		"/": true, "/supervisor": true, "/supervisor/log": true, "/events": true, "/inbox/a": true, "/doc/a.md": true,
		"/task/t1": true, "/attempt/a1": true, "/tasks": true, "/ref/t1": true, "/decision/d1": true, "/connect": true,
		"/alerts": true, "/pair": true, "/models/refresh": true, "/nope": true, "/api": true, "/apiv1": true,
		"/api/v1": false, "/api/v1/status": false, "/alerts/feed": false, "/alerts/feeds": true, "/sw.js": false,
		"/static/board.css": false, "/static": true,
	} {
		if got := pageGated(path); got != want {
			t.Errorf("pageGated(%q) = %v, want %v", path, got, want)
		}
	}
}
