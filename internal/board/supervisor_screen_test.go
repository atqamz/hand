package board_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestPressesTakeAnOrderedSequence(t *testing.T) {
	fx := newFixture(t)
	fx.supervisor(t, state.AttemptRunning, "gen-1")
	h := fx.handler()
	res := post(h, "/supervisor/keys", url.Values{"revision": {"7"}, "keys": {"down down enter"}})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("sequence press = %d", res.StatusCode)
	}
	if loc := res.Header.Get("Location"); loc != "/" {
		t.Fatalf("sequence press returned to %q", loc)
	}
	want := []string{"supervisor", "keys", "--revision", "7", "down", "down", "enter"}
	if got := fx.called(); len(got) != 1 || !slices.Equal(got[0], want) {
		t.Fatalf("sequence press called %q, want %q", got, want)
	}
}

func TestASequenceWithADisallowedKeyIsRefused(t *testing.T) {
	fx := newFixture(t)
	fx.supervisor(t, state.AttemptRunning, "gen-1")
	res := post(fx.handler(), "/supervisor/keys", url.Values{"revision": {"7"}, "keys": {"down ctrl+c"}})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("disallowed sequence = %d", res.StatusCode)
	}
	if got := fx.called(); len(got) != 0 {
		t.Fatalf("control called: %q", got)
	}
}

func TestAStaleSequenceIsRefused(t *testing.T) {
	fx := newFixture(t)
	fx.supervisor(t, state.AttemptRunning, "gen-1")
	fx.fail = fmt.Errorf("%w: the screen changed since revision 7; nothing was sent", state.ErrConflict)
	rec := request(fx.handler(), "POST", "/supervisor/keys", url.Values{"csrf": {token}, "revision": {"7"}, "keys": {"down enter"}}, true)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "The screen changed, try again") {
		t.Fatalf("stale sequence = %d:\n%s", rec.Code, rec.Body.String())
	}
}
