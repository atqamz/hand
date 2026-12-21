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

func TestCacheReusesTheSessionAndForgetsAnEndedAttempt(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	session := "33333333-3333-4333-8333-333333333333"
	line := `{"type":"assistant","timestamp":"2026-09-26T00:00:00Z","message":{"id":"m1","model":"sonnet","stop_reason":"end_turn","usage":{"input_tokens":10,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0},"content":[{"type":"text","text":"x"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	rd := &transcript.Reader{Paths: transcript.Paths{Claude: filepath.Join(home, ".claude")}}
	getenv := func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
	a := state.Attempt{ID: 7, TaskID: 1, Harness: "claude", Status: state.AttemptRunning, Argv: []string{"claude", "--session-id", session}}
	var cache tokenusage.Cache
	got := cache.Attempt(context.Background(), rd, getenv, home, a)
	if got.Input != 10 {
		t.Fatalf("usage = %+v, want input 10", got)
	}
	noArgv := a
	noArgv.Argv = nil
	if got := cache.Attempt(context.Background(), rd, getenv, home, noArgv); got.Input != 10 {
		t.Fatalf("cached usage = %+v, want input 10", got)
	}
	cache.Forget(rd, nil)
	if got := rd.Usage("claude", session); got.Known() {
		t.Fatalf("reader kept usage %+v after Forget", got)
	}
}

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
