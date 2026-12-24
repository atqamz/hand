package board_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

func claudeTurns(from, to int) string {
	var b strings.Builder
	for i := from; i < to; i++ {
		at := frozen.Add(time.Duration(i-600) * time.Minute).Format("2006-01-02T15:04:05.000Z")
		user := fmt.Sprintf("question %d", i)
		if i%3 > 0 {
			user = fmt.Sprintf("[hand v1 wake]\\nt%d reported done", i)
		}
		fmt.Fprintf(&b, `{"type":"attachment","timestamp":%q,"attachment":{"type":"hook_success","stdout":"a \"user\" line"}}`+"\n", at)
		fmt.Fprintf(&b, `{"type":"user","timestamp":%q,"message":{"role":"user","content":"%s"}}`+"\n", at, user)
		fmt.Fprintf(&b, `{"type":"assistant","timestamp":%q,"message":{"id":"u%d","model":"claude-opus-5-6","stop_reason":"tool_use","usage":{"input_tokens":3,"cache_read_input_tokens":%d,"output_tokens":7},"content":[{"type":"text","text":"Looking."},{"type":"tool_use","id":"c%d","name":"Bash","input":{"command":"ls"}}]}}`+"\n", at, i, 1000+i, i)
		fmt.Fprintf(&b, `{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"c%d","content":"ok"}]},"toolUseResult":{"stdout":"ok"}}`+"\n", at, i)
		fmt.Fprintf(&b, `{"type":"assistant","timestamp":%q,"message":{"id":"e%d","model":"claude-opus-5-6","stop_reason":"end_turn","usage":{"input_tokens":3,"cache_read_input_tokens":%d,"output_tokens":7},"content":[{"type":"text","text":"answer %d"}]}}`+"\n", at, i, 2000+i, i)
	}
	return b.String()
}

func TestTheTimelineAnswerSurvivesEveryChangeOfASessionFile(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	root := t.TempDir()
	put := func(body string, path ...string) string {
		t.Helper()
		name := filepath.Join(append([]string{root}, path...)...)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return name
	}
	fx.options.Transcript = &transcript.Reader{Paths: transcript.Paths{
		Claude: filepath.Join(root, "claude"), Codex: filepath.Join(root, "codex"), Copilot: filepath.Join(root, "copilot"),
		Omp: filepath.Join(root, "omp"), CommandCode: filepath.Join(root, "commandcode"),
	}}
	start := func(harness, session string) {
		t.Helper()
		ctx := context.Background()
		if last, ok, err := fx.st.LatestSupervisor(ctx); err != nil || !ok {
			t.Fatal(ok, err)
		} else if _, err := fx.st.EndSupervisor(ctx, last.ID, state.AttemptStopped, "test"); err != nil {
			t.Fatal(err)
		}
		sup, err := fx.st.AddSupervisor(ctx, state.SupervisorSpec{Harness: harness, Model: "m-" + session, Argv: []string{"/bin/" + harness, "x"}, Session: session})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fx.st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
			t.Fatal(err)
		}
	}
	h := fx.handler()
	var out bytes.Buffer
	step := func(name string) {
		t.Helper()
		fmt.Fprintf(&out, "== %s\n", name)
		for before, page := "", 0; ; page++ {
			_, tl := apiInto[board.APITimeline](t, h, "/api/v1/timeline"+before)
			fmt.Fprintf(&out, "-- %q older %d note %q\n", before, tl.Older, tl.Note)
			sum := sha256.New()
			for _, e := range tl.Entries {
				raw, err := json.Marshal(e)
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprintf(sum, "%s\n", raw)
				if page == 0 || strings.HasPrefix(name, "every") {
					fmt.Fprintf(&out, "%s\n", raw)
				}
			}
			fmt.Fprintf(&out, "%x\n", sum.Sum(nil))
			if tl.Older == 0 {
				break
			}
			before = fmt.Sprintf("?before=%d", tl.Older)
		}
		sup, _, err := fx.st.LatestSupervisor(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		r := fx.options.Transcript
		fmt.Fprintf(&out, "%+v %+v\n", r.Status(sup.Harness, sup.Session), r.Usage(sup.Harness, sup.Session))
	}
	put(claudeTurns(0, 12), "claude", "projects", "-fleet", claudeSession+".jsonl")
	for i, f := range []struct{ harness, fixture, path string }{
		{"codex", "codex-calm.jsonl", "codex/sessions/2026/09/28/rollout-1.jsonl"},
		{"omp", "omp-calm.jsonl", "omp/sessions/-fleet/1_omp-1.jsonl"},
		{"commandcode", "commandcode-calm.jsonl", "commandcode/projects/-fleet/commandcode-1.jsonl"},
		{"copilot", "copilot-calm.jsonl", "copilot/session-state/copilot-1/events.jsonl"},
	} {
		body, err := os.ReadFile(filepath.Join("..", "transcript", "testdata", f.fixture))
		if err != nil {
			t.Fatal(err)
		}
		put(string(body), filepath.FromSlash(f.path))
		start(f.harness, f.harness+"-1")
		if i == 0 {
			step("a codex supervisor after a claude one")
		}
	}
	for i := range 3 {
		put(claudeTurns(20+i*10, 28+i*10), "claude", "projects", "-fleet", fmt.Sprintf("old-%d.jsonl", i))
		start("claude", fmt.Sprintf("old-%d", i))
	}
	start("claude", "missing")
	step("every older session and a live one without a file")
	start("claude", "live")
	path := put(claudeTurns(100, 110)+`{"type":"user","timest`, "claude", "projects", "-other", "live.jsonl")
	step("a rollover to a file that ends inside a line")
	put(claudeTurns(100, 114), "claude", "projects", "-other", "live.jsonl")
	step("the file grew")
	put(claudeTurns(100, 103), "claude", "projects", "-other", "live.jsonl")
	step("the file was cut")
	put(claudeTurns(200, 206), "claude", "projects", "-fleet", "live.jsonl")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	step("the file moved to another folder with other lines")
	if err := os.Remove(filepath.Join(root, "claude", "projects", "-fleet", "live.jsonl")); err != nil {
		t.Fatal(err)
	}
	step("the file was removed")

	file := filepath.Join("testdata", "timeline-files.txt")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(file, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (run with UPDATE_GOLDEN=1 to write it)", err)
	}
	if !bytes.Equal(out.Bytes(), want) {
		got, wants := strings.Split(out.String(), "\n"), strings.Split(string(want), "\n")
		for i := range min(len(got), len(wants)) {
			if got[i] != wants[i] {
				t.Fatalf("line %d of %s:\n got %s\nwant %s", i+1, file, got[i], wants[i])
			}
		}
		t.Fatalf("%d lines, want %d", len(got), len(wants))
	}
}
