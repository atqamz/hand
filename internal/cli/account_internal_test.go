package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

func TestTranscriptsOfAnAccountAddedLaterAreFound(t *testing.T) {
	t.Parallel()
	const id = "0f8b1c2e-5d3a-4b6f-9c1d-2e7a8b9c0d1e"
	cases := []struct{ harness, file, body string }{
		{"claude", "projects/-fleet/" + id + ".jsonl", `{"type":"user","message":{"role":"user","content":"hello"}}`},
		{"codex", "sessions/2026/12/24/rollout-" + id + ".jsonl", `{"type":"session_meta","payload":{"id":"` + id + `"}}` + "\n" + `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}`},
	}
	for _, c := range cases {
		t.Run(c.harness, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"HOME": t.TempDir(), "SECONDHAND_HOME": t.TempDir(), "PATH": t.TempDir()}
			r := &runner{env: Env{Getenv: func(k string) string { return env[k] }}, home: t.TempDir()}
			reader := &transcript.Reader{Paths: r.transcriptPaths()}

			folder := t.TempDir()
			path := filepath.Join(folder, filepath.FromSlash(c.file))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(c.body+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(map[string]map[string]string{c.harness: {"work": folder}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(env["SECONDHAND_HOME"], "accounts.json"), b, 0o600); err != nil {
				t.Fatal(err)
			}

			got, err := reader.Read(context.Background(), c.harness, id, "/fleet")
			if err != nil || len(got) != 1 || got[0].Text != "hello" {
				t.Fatalf("Read = %+v, %v", got, err)
			}
		})
	}
}

func TestNoStartOnAnAccountOfAHarnessThatThisHandDoesNotKnow(t *testing.T) {
	t.Parallel()
	ran := func(account string) state.Attempt { return state.Attempt{ID: 3, Harness: "omp", Account: account} }
	cases := []struct {
		name     string
		defaults state.AccountDefaults
		prev     state.Attempt
		want     string
	}{
		{"nothing chosen", nil, state.Attempt{}, ""},
		{"another harness's choice", state.AccountDefaults{{Harness: "claude", Name: "work"}}, state.Attempt{}, ""},
		{"continued on one", nil, ran("work"), "a3 ran on omp (work) and this Hand does not know omp accounts"},
		{"the fleet's", state.AccountDefaults{{Harness: "omp", Name: "work"}}, state.Attempt{}, "`hand account default omp --clear`"},
		{"continued on default under a named one", state.AccountDefaults{{Harness: "omp", Name: "work"}}, ran("default"), ""},
		{"continued with no account noted under a named one", state.AccountDefaults{{Project: "app", Harness: "omp", Name: "work"}}, ran(""), ""},
		{"the project's default over the fleet's account", state.AccountDefaults{{Harness: "omp", Name: "work"}, {Project: "app", Harness: "omp", Name: "default"}}, state.Attempt{}, ""},
	}
	for _, c := range cases {
		err := unknownChoice(c.defaults, "attempt start", "app", "omp", c.prev)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

func TestSignInCommandRunsAsPrinted(t *testing.T) {
	t.Parallel()
	cases := []struct{ goos, harness, folder, state, want string }{
		{"linux", "claude", "/home/me/.secondhand/accounts/claude-work", accountSignedOut, "CLAUDE_CONFIG_DIR=/home/me/.secondhand/accounts/claude-work claude"},
		{"darwin", "claude", "/Users/me/it's here", accountNoFolder, `CLAUDE_CONFIG_DIR='/Users/me/it'\''s here' claude`},
		{"linux", "codex", "/home/me/.secondhand/accounts/codex-work", accountSignedOut, "CODEX_HOME=/home/me/.secondhand/accounts/codex-work codex login"},
		{"linux", "codex", "/home/me/.secondhand/accounts/codex-work", accountNoFolder, "mkdir -p /home/me/.secondhand/accounts/codex-work && CODEX_HOME=/home/me/.secondhand/accounts/codex-work codex login"},
		{"windows", "claude", `C:\Users\me\.secondhand\accounts\claude-work`, accountSignedOut, `$env:CLAUDE_CONFIG_DIR='C:\Users\me\.secondhand\accounts\claude-work'; claude`},
		{"windows", "codex", `C:\it's`, accountNoFolder, `mkdir 'C:\it''s'; $env:CODEX_HOME='C:\it''s'; codex login`},
	}
	for _, c := range cases {
		if got := signInCommand(c.goos, harness.Account{Harness: c.harness, Folder: c.folder}, c.state); got != c.want {
			t.Errorf("%s %s %s = %q, want %q", c.goos, c.harness, c.state, got, c.want)
		}
	}
}
