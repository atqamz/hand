package androidrel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func serve(t *testing.T, code int, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestNewest(t *testing.T) {
	for name, tc := range map[string]struct {
		code       int
		body, want string
		fail       bool
	}{
		"highest by number":                        {200, `[{"tag_name":"android-v0.1.9"},{"tag_name":"android-v0.1.10"},{"tag_name":"android-v0.2.0"},{"tag_name":"android-v0.10.0"}]`, "0.10.0", false},
		"skips drafts, prereleases and other tags": {200, `[{"tag_name":"v9.0.0"},{"tag_name":"edge","prerelease":true},{"tag_name":"android-v0.3.0","draft":true},{"tag_name":"android-v0.4.0","prerelease":true},{"tag_name":"android-v0.1.1-rc1"},{"tag_name":"android-v1.0"},{"tag_name":"android-v0.1.0"}]`, "0.1.0", false},
		"none":     {200, `[{"tag_name":"v0.16.0"}]`, "", false},
		"refused":  {403, `{"message":"rate limit"}`, "", true},
		"not json": {200, `<html>`, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := serve(t, tc.code, tc.body)
			got, err := Newest(context.Background(), srv.Client(), srv.URL)
			if (err != nil) != tc.fail || got != tc.want {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}

func TestLatestAnswersAtOnceAndCaches(t *testing.T) {
	srv, hits := serve(t, 200, `[{"tag_name":"android-v0.1.1"}]`)
	now := time.Unix(1000, 0)
	var clock atomic.Int64
	l := &Latest{URL: srv.URL, Client: srv.Client(), Now: func() time.Time { return now.Add(time.Duration(clock.Load())) }}
	if got := l.Version(); got != "" {
		t.Fatalf("first answer waited for the lookup: %q", got)
	}
	eventually(t, func() bool { return l.Version() == "0.1.1" })
	l.Version()
	l.Version()
	if hits.Load() != 1 {
		t.Fatalf("lookups = %d, want 1 inside the cache window", hits.Load())
	}
	clock.Store(int64(successTTL + time.Second))
	l.Version()
	eventually(t, func() bool { return hits.Load() == 2 })
}

func TestLatestKeepsTheLastAnswerWhenALookupFails(t *testing.T) {
	var fail atomic.Bool
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`[{"tag_name":"android-v0.1.1"}]`))
	}))
	defer srv.Close()
	var clock atomic.Int64
	l := &Latest{URL: srv.URL, Client: srv.Client(), Now: func() time.Time { return time.Unix(1000, 0).Add(time.Duration(clock.Load())) }}
	l.Version()
	eventually(t, func() bool { return l.Version() == "0.1.1" })
	fail.Store(true)
	clock.Store(int64(successTTL + time.Second))
	l.Version()
	eventually(t, func() bool { return hits.Load() == 2 })
	eventually(t, func() bool { l.mu.Lock(); defer l.mu.Unlock(); return !l.busy })
	if got := l.Version(); got != "0.1.1" {
		t.Fatalf("after a failed lookup = %q", got)
	}
	if hits.Load() != 2 {
		t.Fatalf("a failed lookup was retried at once: %d", hits.Load())
	}
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("condition not met in 5s")
}
