package cli_test

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/state"
)

func TestCleanThroughTheAPIGuardsTheDirtyList(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	wt := fx.h.worktree("t1-a1")
	if err := os.WriteFile(filepath.Join(wt, "wip.txt"), []byte("draft"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.KeepAttempt(t.Context(), 1, "it has uncommitted changes"); err != nil {
		t.Fatal(err)
	}
	ctl, dirty := cli.CleanHooks(fx.h.env(io.Discard, io.Discard), fx.h.home, "", st)
	const token = "clean-api-token"
	h := board.New(st, token, board.Options{Controls: true, Control: ctl, Dirty: dirty, Home: fx.h.home, Now: fx.h.clock})
	do := func(req *http.Request) *httptest.ResponseRecorder {
		req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	var sess struct{ Data board.APISession }
	if err := json.Unmarshal(do(httptest.NewRequest("GET", "/api/v1/session", nil)).Body.Bytes(), &sess); err != nil {
		t.Fatal(err)
	}
	read := func() board.APIAttemptDetail {
		t.Helper()
		var env struct{ Data board.APIAttemptDetail }
		rec := do(httptest.NewRequest("GET", "/api/v1/attempt/a1", nil))
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || rec.Code != 200 {
			t.Fatalf("GET attempt = %d %s", rec.Code, rec.Body)
		}
		return env.Data
	}
	clean := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/attempt/a1/clean", strings.NewReader(body))
		req.Header.Set("X-Hand-CSRF", sess.Data.CSRF)
		return do(req)
	}

	shown := read()
	if shown.Attempt.Kept != "it has uncommitted changes" || shown.Dirty == nil || shown.Dirty.Total != 1 || shown.Dirty.Paths[0] != "?? wip.txt" {
		t.Fatalf("attempt = %+v dirty = %+v", shown.Attempt, shown.Dirty)
	}
	if out := fx.h.ok("attempt", "show", "a1"); !strings.Contains(out, "kept: it has uncommitted changes") {
		t.Fatalf("attempt show does not name the kept reason:\n%s", out)
	}
	if rec := clean(`{"discard":false,"digest":"` + shown.Dirty.Digest + `"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "uncommitted changes") {
		t.Fatalf("clean without discard = %d %s", rec.Code, rec.Body)
	}
	if err := os.WriteFile(filepath.Join(wt, "later.txt"), []byte("more"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := clean(`{"discard":true,"digest":"` + shown.Dirty.Digest + `"}`); rec.Code != http.StatusConflict {
		t.Fatalf("clean with a stale digest = %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("a refused clean removed the worktree: %v", err)
	}

	fresh := read()
	if fresh.Dirty.Total != 2 {
		t.Fatalf("dirty = %+v", fresh.Dirty)
	}
	if rec := clean(`{"discard":true,"digest":"` + fresh.Dirty.Digest + `"}`); rec.Code != 200 {
		t.Fatalf("clean with discard = %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(wt); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("worktree still there: %v", err)
	}
	if out, err := exec.Command("git", "-C", fx.repo, "rev-parse", "--verify", fx.h.branch("t1-a1")).CombinedOutput(); err != nil {
		t.Fatalf("branch deleted: %s", out)
	}
	if got := read(); got.Attempt.CleanedAt == "" || got.Dirty != nil {
		t.Fatalf("after clean: %+v", got)
	}
	events, err := st.RecentEventsOf(t.Context(), []string{"attempt.cleaned"}, 5)
	if err != nil || len(events) != 1 {
		t.Fatalf("attempt.cleaned events = %v, %v", events, err)
	}
}

type cleanBoard struct {
	fx    *attemptFixture
	st    *state.Store
	h     http.Handler
	token string
	csrf  string
}

func openCleanBoard(t *testing.T, keep bool) cleanBoard {
	t.Helper()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if keep {
		if err := st.KeepAttempt(t.Context(), 1, "it has uncommitted changes"); err != nil {
			t.Fatal(err)
		}
	}
	ctl, dirty := cli.CleanHooks(fx.h.env(io.Discard, io.Discard), fx.h.home, "", st)
	const token = "clean-api-token"
	h := board.New(st, token, board.Options{Controls: true, Control: ctl, Dirty: dirty, Home: fx.h.home, Now: fx.h.clock})
	var sess struct{ Data board.APISession }
	req := httptest.NewRequest("GET", "/api/v1/session", nil)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &sess); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("session = %d %s: %v", rec.Code, rec.Body, err)
	}
	return cleanBoard{fx: fx, st: st, h: h, token: token, csrf: sess.Data.CSRF}
}

func (b cleanBoard) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: b.token})
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, req)
	return rec
}

func (b cleanBoard) post(t *testing.T, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("X-Hand-CSRF", b.csrf)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: b.token})
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, req)
	return rec
}

func TestDirtyPathsKeepSpacesAndQuotes(t *testing.T) {
	t.Parallel()
	b := openCleanBoard(t, true)
	wt := b.fx.h.worktree("t1-a1")
	names := []string{"space name.txt"}
	want := []string{`?? "dir with space/file name.txt"`, `?? "space name.txt"`}
	if runtime.GOOS != "windows" {
		names = append(names, `quote"name.txt`, `back\slash.txt`)
		want = append(want, `?? "back\\slash.txt"`, `?? "quote\"name.txt"`)
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(wt, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(wt, "dir with space"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "dir with space", "file name.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := b.get(t, "/api/v1/attempt/a1")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET attempt = %d %s", rec.Code, rec.Body)
	}
	var env struct{ Data board.APIAttemptDetail }
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	dirty := env.Data.Dirty
	if dirty == nil || dirty.Total != len(want) {
		t.Fatalf("dirty = %+v, want %d entries", dirty, len(want))
	}
	for _, line := range want {
		if !slices.Contains(dirty.Paths, line) {
			t.Fatalf("dirty paths %q lack %q", dirty.Paths, line)
		}
	}
}

func TestADirtyListFromAGoneWorktreeIsAnEmptyArray(t *testing.T) {
	t.Parallel()
	b := openCleanBoard(t, true)
	if err := os.RemoveAll(b.fx.h.worktree("t1-a1")); err != nil {
		t.Fatal(err)
	}
	rec := b.get(t, "/api/v1/attempt/a1")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET attempt = %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"paths":[]`) || strings.Contains(body, `"paths":null`) {
		t.Fatalf("gone worktree dirty list is not an empty array: %s", body)
	}
	var env struct{ Data board.APIAttemptDetail }
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Dirty == nil || env.Data.Dirty.Paths == nil || len(env.Data.Dirty.Paths) != 0 || env.Data.Dirty.Total != 0 {
		t.Fatalf("dirty = %+v", env.Data.Dirty)
	}
}

func TestCleanThroughTheAPIMapsAnUntrustedProjectToBadRequest(t *testing.T) {
	t.Parallel()
	b := openCleanBoard(t, false)
	gitIn(t, b.fx.repo, "config", "core.sshCommand", "echo changed")
	rec := b.post(t, "/api/v1/attempt/a1/clean", `{"discard":false}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "git settings of project app changed") {
		t.Fatalf("clean with an untrusted project = %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(b.fx.h.worktree("t1-a1")); err != nil {
		t.Fatalf("a refused clean removed the worktree: %v", err)
	}
	a, err := b.st.Attempt(t.Context(), 1)
	if err != nil || a.CleanedAt != "" {
		t.Fatalf("attempt after a refused clean = %+v: %v", a, err)
	}
}
