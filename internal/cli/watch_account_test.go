package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func TestTheWatcherSearchesTheCodexFolderOfTheAttemptsAccount(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home, user, work := t.TempDir(), t.TempDir(), t.TempDir()
	worktree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "accounts.json"), []byte(`{"codex":{"work":`+strconv.Quote(work)+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(filepath.Join(home, "hand.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateFleet(ctx, "f"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddProject(ctx, "hand", worktree, ""); err != nil {
		t.Fatal(err)
	}
	task, err := st.AddTask(ctx, "hand", "Fix login", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	marker := "You are worker a1 of the Hand fleet f."
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "codex", Account: "work", Argv: []string{"codex", marker}}, worktree)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	for folder, id := range map[string]string{work: "on-work", filepath.Join(user, ".codex"): "on-default"} {
		dir := filepath.Join(folder, "sessions", time.Now().Format("2006"), time.Now().Format("01"), time.Now().Format("02"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := `{"type":"session_meta","payload":{"id":"` + id + `","cwd":` + strconv.Quote(a.Worktree) + `,"timestamp":"` + at + `"}}` + "\n" +
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":` + strconv.Quote(marker) + `}]}}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, "rollout-"+id+".jsonl"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	vars := map[string]string{"HOME": user, "SECONDHAND_HOME": home}
	w := &watcher{r: &runner{env: Env{Getenv: func(k string) string { return vars[k] }}}, st: st}

	if id := (&codexSource{transcriptSource{w, "codex"}}).attemptSession(ctx, a); id != "on-work" {
		t.Fatalf("session = %q, want the one in the account's folder", id)
	}
}
