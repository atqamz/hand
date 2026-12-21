package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func TestStoreSupervisorUsageUsesTheSessionOrigin(t *testing.T) {
	home := t.TempDir()
	st, err := state.Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	session := "11111111-1111-4111-8111-111111111111"
	s1, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "opus", Effort: "high", Argv: []string{"claude"}, Session: session})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, s1.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 2, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EndSupervisor(ctx, s1.ID, state.AttemptExited, "done"); err != nil {
		t.Fatal(err)
	}
	s2, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "opus", Effort: "high", Argv: []string{"claude"}, Session: session})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, s2.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t2", PaneID: "p2", PID: 3, StartMarker: "m2"}); err != nil {
		t.Fatal(err)
	}
	ended, err := st.EndSupervisor(ctx, s2.ID, state.AttemptExited, "done")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".claude", "projects", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","timestamp":"2026-09-26T00:00:00Z","message":{"id":"m1","model":"claude-opus-5-5","stop_reason":"end_turn","usage":{"input_tokens":150,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0},"content":[{"type":"text","text":"x"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &runner{home: home, env: Env{Getenv: func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}}}
	if err := r.storeSupervisorUsage(ctx, st, ended); err != nil {
		t.Fatal(err)
	}
	all, err := st.Usages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Kind != state.UsageSupervisor || all[0].ID != s1.ID || all[0].Input != 150 {
		t.Fatalf("usages = %+v, want one row on s%d with input 150", all, s1.ID)
	}
}
