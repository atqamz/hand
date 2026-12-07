package board_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
)

const secret = "fixture-secret-never-served"

const design = "# Export design\n\nProposal for t1. See the [API notes](api.md) and the [old notes](../t0/notes.md).\n\n## Goals\n\n- [x] one job per night\n- [ ] a backfill\n\n| stage | runtime |\n|---|---:|\n| extract | 14 min |\n\n```json\n{\"rows\": 1}\n```\n\n![flow](images/flow.png)\n\nRaw HTML stays text: <script>alert(1)</script>\n"

var flowPNG = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)

func fleetFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	home := t.TempDir()
	for rel, data := range files {
		p := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func viewer(t *testing.T, files map[string]string) (http.Handler, string) {
	t.Helper()
	home := fleetFolder(t, files)
	return board.New(open(t), token, board.Options{Home: home, Controls: true}), home
}

func headers(t *testing.T, what string, rec *httptest.ResponseRecorder, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s: %s = %q, want %q", what, k, got, v)
		}
	}
}

func refused(t *testing.T, h http.Handler, path, words string) {
	t.Helper()
	rec := request(h, "GET", path, nil, true)
	e := testAPIError(t, rec, http.StatusForbidden, "forbidden")
	if e.Message != words || strings.Contains(rec.Body.String(), secret) {
		t.Errorf("%s = %q, want 403 %q", path, e.Message, words)
	}
}

var policy = map[string]string{
	"hidden":  "the Board does not show Hand's own files, dot files, backups/, cache/, luvus/, locks/ or projects/",
	"outside": "this path leads outside the fleet folder, so the Board does not show it",
	"kind":    "the Board shows files and folders only",
}
