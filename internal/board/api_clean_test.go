package board_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestAPIAttemptCleanGuardsTheDirtyList(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	a := attempt(t, fx.st, active(t, fx.st, "Fix login").ID, state.AttemptStopped, "stopped by operator")
	if err := fx.st.KeepAttempt(ctx, a.ID, "it has uncommitted changes"); err != nil {
		t.Fatal(err)
	}
	dirty := make([]string, 60)
	for i := range dirty {
		dirty[i] = "?? scratch/" + strconv.Itoa(i) + ".txt"
	}
	var calls [][]string
	fx.options.Dirty = func(context.Context, int64) ([]string, error) { return dirty, nil }
	fx.options.Control = func(ctx context.Context, call ...string) (string, error) {
		calls = append(calls, slices.Clone(call))
		_, err := fx.st.CleanAttempt(ctx, a.ID)
		return "", err
	}
	fx.options.Now = func() time.Time { return time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC) }
	h := fx.handler()
	_, got := apiInto[board.APIAttemptDetail](t, h, "/api/v1/attempt/a1")
	if got.Attempt.Kept != "it has uncommitted changes" || got.Dirty == nil || got.Dirty.Total != 60 || len(got.Dirty.Paths) != 50 || got.Dirty.Paths[0] != dirty[0] {
		t.Fatalf("attempt = %+v dirty = %+v", got.Attempt, got.Dirty)
	}
	digest := got.Dirty.Digest

	for _, bad := range []map[string]any{{"discard": true}, {"discard": true, "digest": "short"}, {"digest": "XYZ"}, {"discard": "yes", "digest": digest}, {"discard": true, "digest": digest, "extra": 1}} {
		testAPIError(t, apiPost(t, h, "/api/v1/attempt/a1/clean", bad, token, true), http.StatusBadRequest, "bad_request")
	}
	dirty = append(dirty, "?? late.txt")
	testAPIError(t, apiPost(t, h, "/api/v1/attempt/a1/clean", map[string]any{"discard": true, "digest": digest}, token, true), http.StatusConflict, "conflict")
	testAPIError(t, apiPost(t, h, "/api/v1/attempt/a99/clean", map[string]any{"discard": true, "digest": digest}, token, true), http.StatusNotFound, "not_found")
	testAPIError(t, apiPost(t, h, "/api/v1/attempt/a1/clean", map[string]any{"discard": true, "digest": digest}, "", true), http.StatusForbidden, "csrf_required")
	if len(calls) != 0 {
		t.Fatalf("a refused request still ran %q", calls)
	}

	_, fresh := apiInto[board.APIAttemptDetail](t, h, "/api/v1/attempt/a1")
	if fresh.Dirty.Total != 61 || fresh.Dirty.Digest == digest {
		t.Fatalf("dirty = %+v", fresh.Dirty)
	}
	rec := apiPost(t, h, "/api/v1/attempt/a1/clean", map[string]any{"discard": true, "digest": fresh.Dirty.Digest}, token, true)
	env, done := apiBody[board.APIAttemptDetail](t, rec)
	if want := [][]string{{"attempt", "clean", "--discard", "a1"}}; fmt.Sprint(calls) != fmt.Sprint(want) {
		t.Fatalf("control called %q, want %q", calls, want)
	}
	if env.Receipt != "Cleaned a1" || done.Attempt.CleanedAt == "" || done.Attempt.Kept != "" || done.Dirty != nil {
		t.Fatalf("receipt %q, attempt %+v, dirty %+v", env.Receipt, done.Attempt, done.Dirty)
	}
	var raw struct {
		Data struct {
			Attempt map[string]any `json:"attempt"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if _, present := raw.Data.Attempt["kept"]; present {
		t.Fatalf("kept is still sent after a clean:\n%s", rec.Body)
	}
	_, st := apiInto[board.APIStatus](t, h, "/api/v1/status")
	for _, n := range st.Needs.Items {
		if n.Kind == "kept" {
			t.Fatalf("a kept item is still listed: %+v", n)
		}
	}
	if st.Needs.ClearedToday != 1 {
		t.Fatalf("cleared_today = %d, want 1", st.Needs.ClearedToday)
	}
}

func TestAPIDirtyListIsAnArrayWhenTheWorktreeIsMissing(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	a := attempt(t, fx.st, active(t, fx.st, "Fix login").ID, state.AttemptStopped, "stopped by operator")
	if err := fx.st.KeepAttempt(ctx, a.ID, "it has uncommitted changes"); err != nil {
		t.Fatal(err)
	}
	fx.options.Dirty = func(context.Context, int64) ([]string, error) { return nil, nil }
	h := fx.handler()
	rec := request(h, "GET", "/api/v1/attempt/a1", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET attempt = %d:\n%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(env.Data), `"paths":[]`) || strings.Contains(string(env.Data), `"paths":null`) {
		t.Fatalf("missing-worktree dirty list is not an empty array: %s", env.Data)
	}
	_, got := apiInto[board.APIAttemptDetail](t, h, "/api/v1/attempt/a1")
	if got.Dirty == nil || got.Dirty.Paths == nil || len(got.Dirty.Paths) != 0 || got.Dirty.Total != 0 {
		t.Fatalf("dirty = %+v", got.Dirty)
	}
}
