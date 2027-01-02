package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func workerLine(uuid, kind, extra string, content any) string {
	body, _ := json.Marshal(content)
	return fmt.Sprintf(`{"type":%q,"uuid":%q,"timestamp":"2027-01-01T10:00:00Z"%s,"message":{"model":"claude-made-up","content":%s}}`+"\n", kind, uuid, extra, body)
}

func said(uuid, text string) string {
	return workerLine(uuid, "assistant", "", []map[string]any{{"type": "text", "text": text}})
}

func called(uuid, name string, input map[string]any) string {
	return workerLine(uuid, "assistant", "", []map[string]any{{"type": "tool_use", "id": uuid, "name": name, "input": input}})
}

func workerSession(t *testing.T, root, folder, body string) string {
	t.Helper()
	dir := filepath.Join(root, "projects", folder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, sessionUUID+".jsonl")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func shownBy(t *testing.T, r *Reader) (string, bool) {
	t.Helper()
	got, err := r.Worker(context.Background(), sessionUUID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range got.Entries {
		out = append(out, e.Role+": "+e.Text)
	}
	return strings.Join(out, "\n"), got.More
}

func TestAWorkerSessionShowsWhatTheWorkerSaysAndOneLineForEachTool(t *testing.T) {
	big := strings.Repeat("private file text ", 40<<10)
	for name, tc := range map[string]struct{ body, want string }{
		"every kind of line": {
			workerLine("u1", "user", "", "The whole brief") +
				workerLine("a1", "assistant", "", []map[string]any{{"type": "thinking", "thinking": "a private thought"}, {"type": "text", "text": "I start."}, {"type": "tool_use", "name": "Read", "input": map[string]any{"file_path": "/home/someone/work/search.go"}}}) +
				workerLine("u2", "user", "", []map[string]any{{"type": "tool_result", "tool_use_id": "x", "content": big}}) +
				called("a2", "Edit", map[string]any{"file_path": `C:\work\search.go`, "old_string": big, "new_string": "private"}) +
				called("a3", "Bash", map[string]any{"command": "go test ./harbour", "description": "private words"}) +
				called("a4", "Grep", map[string]any{"pattern": "private"}) +
				called("a5", "WebFetch", map[string]any{"url": "https://someone:private@x.org"}) +
				called("a6", "mcp__browser__open", map[string]any{"url": "private"}) +
				called("a7", "bad name\n", nil) +
				`{"type":"system","subtype":"init","content":"private"}` + "\n" +
				workerLine("u3", "user", `,"isMeta":true`, "private reminder"),
			"worker: I start.\ntool: Read search.go\ntool: Changed search.go\ntool: Ran go test ./harbour\ntool: Searched the files\ntool: Read a web page\ntool: Used mcp__browser__open\ntool: Used a tool",
		},
		"a subagent in the same file": {
			called("a1", "Agent", map[string]any{"prompt": "private", "description": "private"}) +
				workerLine("s1", "assistant", `,"isSidechain":true`, []map[string]any{{"type": "text", "text": "private side"}}) +
				said("a2", "It is back."),
			"tool: Ran a subagent\nworker: It is back.",
		},
		"a compaction": {
			said("a1", "Before.") + `{"type":"system","subtype":"compact_boundary","uuid":"c0"}` + "\n" +
				workerLine("c1", "user", `,"isCompactSummary":true,"isVisibleInTranscriptOnly":true`, "private summary") + said("a2", "After."),
			"worker: Before.\nhand: context compacted\nworker: After.",
		},
		"a resumed session that repeats its lines": {
			said("a1", "One.") + said("a2", "Two.") + said("a1", "One.") + said("a2", "Two.") + said("a3", "Three."),
			"worker: One.\nworker: Two.\nworker: Three.",
		},
		"broken and half-written lines": {
			"not json\n{\"type\":\n" + said("a1", "Whole.") + "\x00\x00\n" + strings.TrimSuffix(said("a2", "Half."), "\"}]}}\n"),
			"worker: Whole.",
		},
		"a last line without its end":      {strings.TrimSuffix(said("a1", "Whole."), "\n"), "worker: Whole."},
		"only the start of a first line":   {`{"type":"user","mess`, ""},
		"an empty file":                    {"", ""},
		"a message the harness made up":    {workerLine("a1", "assistant", "", nil) + strings.Replace(said("a2", "No response requested."), "claude-made-up", "<synthetic>", 1), ""},
		"a line longer than several reads": {said("a1", "First.") + workerLine("u1", "user", "", big+big) + said("a2", "Last."), "worker: First.\nworker: Last."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			workerSession(t, root, "-work", tc.body)
			got, more := shownBy(t, &Reader{Paths: Paths{Claude: root}})
			if got != tc.want || more {
				t.Errorf("more %v, shown\n%s\nwant\n%s", more, got, tc.want)
			}
		})
	}
}

func TestAWorkerSessionIsFoundInEveryFolderThatHoldsIt(t *testing.T) {
	home, account := t.TempDir(), t.TempDir()
	r := &Reader{Paths: Paths{Claude: home, Accounts: func(string) []string { return []string{account} }}}
	if _, err := r.Worker(context.Background(), sessionUUID); !errors.Is(err, ErrNoSession) {
		t.Fatalf("no file: %v", err)
	}
	if _, err := r.Worker(context.Background(), "../"+sessionUUID); !errors.Is(err, ErrNoSession) {
		t.Fatalf("a path as the id: %v", err)
	}
	old := workerSession(t, home, "-work", said("a1", "In the first folder."))
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	moved := workerSession(t, account, "-work-sub", said("a1", "In the first folder.")+said("a2", "In the second."))
	if got, _ := shownBy(t, r); got != "worker: In the first folder.\nworker: In the second." {
		t.Fatalf("two folders: %s", got)
	}
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	if got, _ := shownBy(t, r); got != "worker: In the first folder." {
		t.Fatalf("after one file went: %s", got)
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "elsewhere"), old); err == nil {
		if err := os.WriteFile(filepath.Join(home, "elsewhere"), []byte(said("a1", "Elsewhere.")), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Worker(context.Background(), sessionUUID); !errors.Is(err, ErrNoSession) {
			t.Fatalf("a link in place of the file: %v", err)
		}
	}
}

func TestAWorkerSessionKeepsTheNewestEntriesAndIsReadAgainOnlyAfterAChange(t *testing.T) {
	root := t.TempDir()
	var body strings.Builder
	for i := range 3 * workerKeep {
		body.WriteString(said(fmt.Sprint("a", i), fmt.Sprint("line ", i)))
	}
	path := workerSession(t, root, "-work", body.String())
	opened := 0
	r := &Reader{Paths: Paths{Claude: root}, OpenFile: func(name string) (OpenedFile, error) {
		opened++
		return os.Open(name)
	}}
	for range 3 {
		got, err := r.Worker(context.Background(), sessionUUID)
		if err != nil || !got.More || len(got.Entries) != workerKeep || got.Entries[0].Text != "line 100" || got.Entries[workerKeep-1].Text != "line 149" {
			t.Fatalf("%d entries, more %v, %v", len(got.Entries), got.More, err)
		}
	}
	if opened != 1 {
		t.Fatalf("an unchanged file was opened %d times", opened)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(said("b", "appended")); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	got, err := r.Worker(context.Background(), sessionUUID)
	if err != nil || opened != 2 || got.Entries[workerKeep-1].Text != "appended" || got.Entries[0].Text != "line 101" {
		t.Fatalf("after a line: opened %d, %v", opened, err)
	}
}

func TestAWorkerSessionThatCannotBeReadSaysWhy(t *testing.T) {
	huge := strings.Repeat("x", workerLimit+workerChunk)
	for name, tc := range map[string]struct {
		body string
		want error
	}{
		"another format":     {"one\ntwo\n{\"no\":\"type\"}\n", ErrUnreadable},
		"one line too large": {said("a1", "Hidden behind it.") + `{"type":"user","x":"` + huge + "\"}\n", ErrTooLarge},
	} {
		root := t.TempDir()
		workerSession(t, root, "-work", tc.body)
		if got, err := (&Reader{Paths: Paths{Claude: root}}).Worker(context.Background(), sessionUUID); !errors.Is(err, tc.want) || len(got.Entries) > 0 {
			t.Errorf("%s: %d entries, %v", name, len(got.Entries), err)
		}
	}
	root := t.TempDir()
	path := workerSession(t, root, "-work", said("a1", strings.Repeat("long ", 1000)))
	shrinks := &Reader{Paths: Paths{Claude: root}, OpenFile: func(name string) (OpenedFile, error) {
		if err := os.Truncate(path, 10); err != nil {
			return nil, err
		}
		return os.Open(name)
	}}
	if _, err := shrinks.Worker(context.Background(), sessionUUID); !errors.Is(err, ErrMoving) {
		t.Errorf("a file that shrinks: %v", err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	workerSession(t, root, "-work", said("a1", "Text."))
	if _, err := (&Reader{Paths: Paths{Claude: root}}).Worker(ended, sessionUUID); !errors.Is(err, context.Canceled) {
		t.Errorf("a request that ended: %v", err)
	}
}
