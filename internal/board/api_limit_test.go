package board_test

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestAPIStatusListsUsageLimits(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	if _, got := apiInto[board.APIStatus](t, h, "/api/v1/status"); got.Limits == nil || len(got.Limits) != 0 {
		t.Fatalf("limits = %#v, want an empty list", got.Limits)
	}
	until := frozen.Add(3 * time.Hour)
	if _, err := fx.st.NoteSupervisorLimited(context.Background(), 1, "claude", "anthropic", "You've hit your session limit", until); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.NoteSupervisorLimited(context.Background(), 1, "codex", "openai", "You've hit your usage limit", time.Time{}); err != nil {
		t.Fatal(err)
	}
	_, got := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if len(got.Limits) != 2 {
		t.Fatalf("limits = %#v", got.Limits)
	}
	byHarness := map[string]board.APILimit{}
	for _, l := range got.Limits {
		byHarness[l.Harness] = l
	}
	if l := byHarness["claude"]; l.Provider != "anthropic" || l.Until != until.UTC().Format(time.RFC3339) {
		t.Fatalf("claude limit = %+v", l)
	}
	if l := byHarness["codex"]; l.Provider != "openai" || l.Until != "" {
		t.Fatalf("codex limit = %+v", l)
	}
	ctx := context.Background()
	task, err := fx.st.AddTask(ctx, "hand", "Fix login", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Account: "work", Argv: []string{"claude"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.st.NoteAttemptLimited(ctx, a.ID, "anthropic", "You've hit your session limit", time.Time{}); err != nil {
		t.Fatal(err)
	}
	_, got = apiInto[board.APIStatus](t, h, "/api/v1/status")
	var accounts []string
	for _, l := range got.Limits {
		if l.Harness == "claude" {
			accounts = append(accounts, l.Account)
		}
	}
	slices.Sort(accounts)
	if !slices.Equal(accounts, []string{"", "work"}) {
		t.Fatalf("claude limits by account = %q", accounts)
	}
}

func TestAPIStatusCursorMovesWhenALimitExpires(t *testing.T) {
	clock := frozen
	fx := newFixture(t)
	fx.st = openClock(t, "f00000000e0aa", func() time.Time { return clock })
	fx.options.Now = func() time.Time { return clock }
	fx.options.Controls = true
	fx.options.Base = ""
	fx.options.Tick = apiTick
	fx.supervisor(t, state.AttemptRunning, "gen-1")
	h := fx.handler()
	until := frozen.Add(time.Hour)
	if _, err := fx.st.NoteSupervisorLimited(context.Background(), 1, "claude", "anthropic", "You've hit your session limit", until); err != nil {
		t.Fatal(err)
	}
	env, got := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if len(got.Limits) != 1 {
		t.Fatalf("limits = %#v", got.Limits)
	}
	clock = until.Add(time.Minute)
	nextTick()
	rec := pollCursor(t, h, "/api/v1/status", env.Cursor)
	if rec.Code != http.StatusOK {
		t.Fatalf("old cursor after the limit expired = %d, want 200:\n%s", rec.Code, rec.Body.String())
	}
}
