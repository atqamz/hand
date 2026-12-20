package board_test

import (
	"context"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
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
}
