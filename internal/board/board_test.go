package board_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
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

func TestScrubKeepsOnlyTheBaseOfAPath(t *testing.T) {
	for in, want := range map[string]string{
		"open /home/me/.codex/models_cache.json: denied":     "open models_cache.json: denied",
		`open D:\a\_temp\x\.codex\models_cache.json: denied`: "open models_cache.json: denied",
		"open D:/a/_temp/x/.codex/models_cache.json: denied": "open models_cache.json: denied",
		`open \\host\share\x\models_cache.json: denied`:      "open models_cache.json: denied",
		`dial \\?\C:\secret\dir\luvus.sock: refused`:         "dial luvus.sock: refused",
		`open C:\Program Files\x\secret.txt: denied`:         "open secret.txt: denied",
		`rename D:\a\x D:\a\y: Access is denied.`:            "rename x y: Access is denied.",
		"`/secret/bin/claude auth status` did not answer":    "`claude auth status` did not answer",
	} {
		if got := board.Scrub(in); got != want {
			t.Fatalf("Scrub(%q) = %q, want %q", in, got, want)
		}
	}
}
