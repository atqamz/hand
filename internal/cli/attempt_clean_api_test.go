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
