package usage_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
	tokenusage "github.com/atqamz/hand/internal/usage"
)

func TestAttemptFindsOMPUsageUnderTheWorktreeAgentFolder(t *testing.T) {
	wt := t.TempDir()
	real, err := filepath.EvalSymlinks(wt)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(wt, ".omp-agent", "sessions", "-work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cwd, err := json.Marshal(real)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"type":"session","version":3,"id":"omp-1","timestamp":"2026-09-26T00:00:01.000Z","cwd":` + string(cwd) + `}` + "\n" +
		`{"type":"message","id":"u0","parentId":null,"timestamp":"2026-09-26T00:00:01.100Z","message":{"role":"user","content":[{"type":"text","text":"hello marker"}]}}` + "\n" +
		`{"type":"message","id":"a0","parentId":"u0","timestamp":"2026-09-26T00:00:02.000Z","message":{"role":"assistant","provider":"p","model":"m","stopReason":"stop","usage":{"input":10,"output":2,"cacheRead":3,"cacheWrite":4},"content":[{"type":"text","text":"done"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "2026-09-26T00-00-00-000Z_omp-1.jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	a := state.Attempt{ID: 1, TaskID: 1, Harness: "omp", Model: "p/m", Argv: []string{"omp", "--model", "m", "hello marker"}, Worktree: wt, CreatedAt: "2026-09-26T00:00:00Z"}
	getenv := func(k string) string {
		if k == "PI_CODING_AGENT_DIR" {
			return ".omp-agent"
		}
		return ""
	}
	got := tokenusage.Attempt(context.Background(), &transcript.Reader{}, getenv, t.TempDir(), a)
	want := transcript.Usage{Input: 10, CacheWrite: 4, CacheRead: 3, Output: 2}
	if got != want {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
}
