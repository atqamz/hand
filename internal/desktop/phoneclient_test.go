package desktop_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/atqamz/hand/internal/desktop"
)

func TestHTTPClientSendsTheTickedFleetsToThePhoneAppRoute(t *testing.T) {
	var mu sync.Mutex
	var path, body, csrf string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/"+fleetID)
		switch rest {
		case "/proof":
			proof(w, r)
		case "/api/v1/session":
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`","name":"golden"},"cursor":"c","generated_at":"x","data":{"csrf":"`+testToken+`"}}`)
		default:
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			path, body, csrf = r.Method+" "+rest, string(raw), r.Header.Get("X-Hand-CSRF")
			mu.Unlock()
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`","name":"golden"},"cursor":"c","generated_at":"x","data":{"app":{"link":"handboard://c#x","fleets":[{"id":"`+fleetID+`","name":"golden"},{"id":"`+secondID+`","name":"kiln"}],"expires_at":"2026-11-24T10:05:00Z"},"fleets":[],"devices":[]}}`)
		}
	}))
	t.Cleanup(srv.Close)
	c := goldenClient(t, srv.URL)
	got, err := c.PhoneApp(context.Background(), fleetID, desktop.PhoneAppRequest{Fleets: []string{secondID}})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if path != "POST /api/v1/phone/app" || body != `{"fleets":["`+secondID+`"]}` || csrf != testToken {
		t.Fatalf("the board saw %q %q csrf %q", path, body, csrf)
	}
	if got.App == nil || len(got.App.Fleets) != 2 || got.App.Link.Reveal() != "handboard://c#x" {
		t.Fatalf("answer = %+v", got.App)
	}
}
