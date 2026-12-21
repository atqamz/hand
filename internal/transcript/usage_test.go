package transcript

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
)

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func TestClaudeUsageSumsEachMessageOnce(t *testing.T) {
	assistant := func(id string, input, creation, read, output int64) string {
		return `{"type":"assistant","timestamp":"2026-09-28T01:00:01Z","message":{"id":"` + id + `","model":"claude-opus-5-5","stop_reason":"end_turn","usage":{"input_tokens":` + itoa(input) + `,"cache_creation_input_tokens":` + itoa(creation) + `,"cache_read_input_tokens":` + itoa(read) + `,"output_tokens":` + itoa(output) + `},"content":[{"type":"text","text":"x"}]}}` + "\n"
	}
	side := `{"type":"assistant","isSidechain":true,"timestamp":"2026-09-28T01:00:02Z","message":{"id":"m3","model":"claude-opus-5-5","stop_reason":"end_turn","usage":{"input_tokens":1,"cache_creation_input_tokens":2,"cache_read_input_tokens":3,"output_tokens":4},"content":[{"type":"text","text":"sub"}]}}` + "\n"
	body := assistant("m1", 10, 20, 30, 40) +
		assistant("m1", 10, 20, 30, 40) +
		assistant("m2", 2, 170, 508139, 5) +
		side
	home, _ := claudeHome(t, body)
	r := &Reader{Paths: Paths{Claude: home}}
	if _, err := r.Read(context.Background(), "claude", sessionUUID, "/f"); err != nil {
		t.Fatal(err)
	}
	got := r.Usage("claude", sessionUUID)
	want := Usage{Input: 13, CacheWrite: 192, CacheRead: 508172, Output: 49}
	if got != want {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
}

func TestCommandCodeUsageSumsEachMessageOnce(t *testing.T) {
	msg := func(id string, input, write, read, output int64) string {
		return `{"type":"message","id":"` + id + `","timestamp":"2026-09-28T01:00:01.000Z","message":{"role":"assistant","content":[{"type":"text","text":"x"}]},"usage":{"inputTokens":` + itoa(input) + `,"cacheWriteTokens":` + itoa(write) + `,"cacheReadTokens":` + itoa(read) + `,"outputTokens":` + itoa(output) + `},"model":"m"}` + "\n"
	}
	body := `{"type":"session","version":3,"id":"cc-1","timestamp":"2026-09-28T01:00:00.000Z","cwd":"/x"}` + "\n" +
		msg("a0", 10, 1, 2, 5) +
		msg("a0", 10, 1, 2, 5) +
		msg("a1", 100, 10, 20, 50)
	home := t.TempDir()
	commandCodeSession(t, home, "cc-1", body)
	r := &Reader{Paths: Paths{CommandCode: home}}
	if _, err := r.Read(context.Background(), "commandcode", "cc-1", ""); err != nil {
		t.Fatal(err)
	}
	got := r.Usage("commandcode", "cc-1")
	want := Usage{Input: 110, CacheWrite: 11, CacheRead: 22, Output: 55}
	if got != want {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
}

func TestOmpUsageSumsEachMessageOnce(t *testing.T) {
	home := t.TempDir()
	fixture, err := os.ReadFile(filepath.Join("testdata", "omp-calm.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	ompSession(t, home, "omp-1", string(fixture))
	r := &Reader{Paths: Paths{Omp: home}}
	if _, err := r.Read(context.Background(), "omp", "omp-1", "/fleets/demo"); err != nil {
		t.Fatal(err)
	}
	got := r.Usage("omp", "omp-1")
	want := Usage{Input: 9664, CacheWrite: 300, CacheRead: 246, Output: 13}
	if got != want {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
}

func TestOpencodeUsageSumsMessagesIncludingReasoning(t *testing.T) {
	export := `{"messages":[` +
		`{"info":{"role":"assistant","finish":"stop","time":{"created":1790570001000},"tokens":{"input":10,"output":5,"reasoning":24,"cache":{"read":1,"write":1}}},"parts":[{"type":"text","text":"first"}]},` +
		`{"info":{"role":"assistant","finish":"stop","time":{"created":1790570003000},"tokens":{"input":1000,"output":9,"cache":{"read":5000,"write":200}}},"parts":[{"type":"text","text":"second"}]}]}`
	bin := fakebin.Install(t, t.TempDir(), "opencode", "opencode", map[string]string{"export": export})
	r := &Reader{Paths: Paths{Opencode: bin, OpencodeData: t.TempDir()}}
	if _, err := r.Read(context.Background(), "opencode", "ses_1", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	got := r.Usage("opencode", "ses_1")
	want := Usage{Input: 1010, CacheWrite: 201, CacheRead: 5001, Output: 14 + 24}
	if got != want {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
}

func TestUsageUnknownHarnessesReportNothing(t *testing.T) {
	home := t.TempDir()
	rollout(t, home, "rollout-2026-09-28T01-00-00-codex-1.jsonl", meta("codex-1")+userLine("hi"))
	r := &Reader{Paths: Paths{Codex: home}}
	if _, err := r.Read(context.Background(), "codex", "codex-1", "/f"); err != nil {
		t.Fatal(err)
	}
	if got := r.Usage("codex", "codex-1"); got.Known() {
		t.Fatalf("codex usage = %+v, want unknown", got)
	}
}
