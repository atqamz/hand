package transcript

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const coldLine = `{"type":"user","timestamp":"t","message":{"role":"user","content":"hi"}}` + "\n"

func coldHome(t *testing.T, sessions int) (string, func(int) string) {
	t.Helper()
	home := t.TempDir()
	id := func(i int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", i) }
	for i := range sessions {
		dir := filepath.Join(home, "projects", fmt.Sprintf("-p%d", i%3))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id(i)+".jsonl"), []byte(coldLine), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home, id
}

func TestASessionThatReadsSlowlyBlocksNoOther(t *testing.T) {
	home, id := coldHome(t, 2)
	entered, release := make(chan struct{}), make(chan struct{})
	previous := openFile
	openFile = func(name string) (openedFile, error) {
		if filepath.Base(name) == id(0)+".jsonl" {
			close(entered)
			<-release
		}
		return previous(name)
	}
	t.Cleanup(func() { openFile = previous })
	r := &Reader{Paths: Paths{Claude: home}}
	slow, other := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := r.Read(context.Background(), "claude", id(0), "/f")
		slow <- err
	}()
	<-entered
	go func() {
		r.Status("claude", id(0))
		r.Usage("claude", id(0))
		_, err := r.Read(context.Background(), "claude", id(1), "/f")
		other <- err
	}()
	select {
	case err := <-other:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Error("a read of another session waited for the slow one")
	}
	close(release)
	if err := <-slow; err != nil {
		t.Fatal(err)
	}
}

func TestColdSessionsShareOneFolderSearch(t *testing.T) {
	home, id := coldHome(t, 21)
	globs := countGlobs(t)
	stillClock(t)
	previous := globFirst
	globFirst = time.Hour
	t.Cleanup(func() { globFirst = previous })
	r := &Reader{Paths: Paths{Claude: home}}
	read := func(i int) {
		t.Helper()
		if got, err := r.Read(context.Background(), "claude", id(i), "/f"); err != nil || len(got) != 1 {
			t.Fatalf("session %d = %d entries, %v", i, len(got), err)
		}
	}
	for i := range 20 {
		read(i)
	}
	if *globs != 1 {
		t.Fatalf("globs = %d, want 1", *globs)
	}
	if err := os.Rename(filepath.Join(home, "projects", "-p2", id(20)+".jsonl"), filepath.Join(home, "projects", "-p0", id(20)+".jsonl")); err != nil {
		t.Fatal(err)
	}
	read(20)
	if *globs != 2 {
		t.Fatalf("globs after a moved file = %d, want 2", *globs)
	}
	if err := os.WriteFile(filepath.Join(home, "projects", "-p0", id(21)+".jsonl"), []byte(coldLine), 0o600); err != nil {
		t.Fatal(err)
	}
	read(21)
	if *globs != 3 {
		t.Fatalf("globs after a new file = %d, want 3", *globs)
	}
}

var claudeRead = map[string]bool{".message.content": true, ".message.content[].text": true, ".message.content[].input.command": true, ".attachment.prompt": true}

func sameForClaude(path string, full, slim any) error {
	switch f := full.(type) {
	case map[string]any:
		s, ok := slim.(map[string]any)
		if !ok || len(s) != len(f) {
			return fmt.Errorf("%s: %v became %v", path, full, slim)
		}
		for k := range f {
			if err := sameForClaude(path+"."+strings.ToLower(k), f[k], s[k]); err != nil {
				return err
			}
		}
		return nil
	case []any:
		s, ok := slim.([]any)
		if !ok || len(s) != len(f) {
			return fmt.Errorf("%s: %v became %v", path, full, slim)
		}
		for i := range f {
			if err := sameForClaude(path+"[]", f[i], s[i]); err != nil {
				return err
			}
		}
		return nil
	case string:
		if slim == "" && len(f) > slimOver/6 && !claudeRead[path] {
			return nil
		}
	}
	if full != slim {
		return fmt.Errorf("%s: %v became %v", path, full, slim)
	}
	return nil
}

func FuzzClaudeSlimKeepsWhatIsRead(f *testing.F) {
	long := strings.Repeat(`a \"quoted\" {word}, \\`, 100)
	f.Add(`{"type":"user","message":{"content":"`+long+`"},"toolUseResult":{"stdout":"`+long+`"}}`, uint(700))
	f.Add(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"`+long+`"}]},{"type":"text","text":"`+long+`"}]}}`, uint(90))
	f.Add(`{"type":"assistant","message":{"id":"m","content":[{"type":"thinking","thinking":"`+long+`","signature":"`+long+`"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command" : "`+long+`","description":"`+long+`"}}],"usage":{"input_tokens":1}}}`, uint(3000))
	f.Add(`{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","prompt":"`+long+`","stdout":"`+long+`"}}`, uint(100))
	f.Add(`{"type":"user","message":{"Content":[{"te\u0078t":"`+long+`"}]}}`, uint(1))
	f.Add(`{"type":"user","message":{"content"`+"\r"+`:"`+long+`"}}`, uint(1))
	f.Fuzz(func(t *testing.T, line string, cut uint) {
		var full, slim any
		if json.Unmarshal([]byte(line), &full) != nil {
			return
		}
		if _, ok := full.(map[string]any); !ok {
			return
		}
		got := claudeSlim([]byte(line))
		if err := json.Unmarshal(got, &slim); err != nil {
			t.Fatalf("%q became %q: %v", line, got, err)
		}
		if err := sameForClaude("", full, slim); err != nil {
			t.Fatal(err)
		}
		whole := strings.TrimSpace(line)
		if torn := claudeSlim([]byte(whole[:cut%uint(len(whole))])); json.Valid(torn) {
			t.Fatalf("a torn line became the valid %q", torn)
		}
	})
}

func TestClaudeSlimDropsToolOutput(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	line := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"` + big + `"}]},"toolUseResult":{"stdout":"` + big + `"}}`
	if n := len(claudeSlim([]byte(line))); n > 200 {
		t.Fatalf("%d of %d bytes are left to decode, want at most 200", n, len(line))
	}
}
