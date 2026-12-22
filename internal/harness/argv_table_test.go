package harness

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestArgvPinsEveryHarness(t *testing.T) {
	type row struct {
		model  string
		effort string
		want   func(effort, prompt, dir string) []string
	}
	rows := map[string]row{
		"claude": {"sonnet", "low", func(e, p, _ string) []string {
			return append(addFlag([]string{"--dangerously-skip-permissions", "--session-id", "<uuid>", "--model", "sonnet"}, "--effort", e), "--strict-mcp-config", p)
		}},
		"codex": {"gpt-6-luna", "medium", func(e, p, dir string) []string {
			a := []string{"--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", dir, "-m", "gpt-6-luna"}
			if e != "" {
				a = append(a, "-c", "model_reasoning_effort="+e)
			}
			return append(a, p)
		}},
		"opencode": {"local/m2", "deep", func(_, p, _ string) []string {
			return []string{"--standalone", "--auto", "--session", "<opencode>", "--prompt", p}
		}},
		"agy": {"gemini-3.8-flash-low", "high", func(_, p, _ string) []string {
			return []string{"--model", "gemini-3.8-flash-low", "--dangerously-skip-permissions", "-i", p}
		}},
		"copilot": {"auto", "high", func(e, p, _ string) []string {
			return append(addFlag([]string{"--no-auto-update", "--model", "auto"}, "--reasoning-effort", e), "--allow-all-tools", "--allow-all-paths", "--session-id", "<uuid>", "-i", p)
		}},
		"omp": {"commandcode/deepseek/deepseek-v4.1-flash", "low", func(e, p, _ string) []string {
			return append(addFlag([]string{"--auto-approve", "--no-title", "--model", "commandcode/deepseek/deepseek-v4.1-flash"}, "--thinking", e), "--", p)
		}},
		"commandcode": {"deepseek/deepseek-v4-pro", "high", func(e, p, _ string) []string {
			return append(addFlag([]string{"--yolo", "-t", "--skip-onboarding", "--no-auto-update", "--safe-mode", "-m", "deepseek/deepseek-v4-pro"}, "--effort", e), p)
		}},
	}
	const (
		emptyErr = "invalid: prompt must not be empty"
		dashErr  = "invalid: prompt must not start with '-', or the harness reads it as a flag"
		nulErr   = "invalid: prompt must not contain NUL"
		longErr  = "invalid: prompt is 16385 bytes; luvus accepts at most 16384 per argument; shorten it, or write the long text to a file and make the prompt say to read that file"
	)
	prompts := []struct{ name, prompt, err string }{
		{"plain", "fix it; rm -rf $HOME `x` \"quoted\"\nsecond line", ""},
		{"dash", "-p trick", dashErr},
		{"nul", "a\x00b", nulErr},
		{"empty", "", emptyErr},
		{"blank", "  ", emptyErr},
		{"long", strings.Repeat("x", 16385), longErr},
	}
	spaced := filepath.Join(t.TempDir(), "my fleet")
	for _, h := range state.Harnesses {
		r, ok := rows[h]
		if !ok {
			t.Errorf("harness %q has no launch argv row", h)
			continue
		}
		for _, effort := range []string{"", r.effort} {
			label := effort
			if label == "" {
				label = "none"
			}
			for _, p := range prompts {
				name := h + "/" + p.name + "/effort=" + label
				dir := ""
				if h == "codex" {
					dir = spaced
				}
				got, err := Argv("/bin/"+h, Spec{h, r.model, effort}, p.prompt, dir, "")
				wantErr := p.err
				if h == "omp" && p.name == "dash" {
					wantErr = ""
				}
				if wantErr != "" {
					if err == nil || !errors.Is(err, state.ErrInvalid) || err.Error() != wantErr || got != nil {
						t.Errorf("%s: argv %q err %v; want refusal %q", name, got, err, wantErr)
					}
					continue
				}
				want := append([]string{"/bin/" + h}, r.want(effort, p.prompt, dir)...)
				if err != nil || !slices.Equal(normArgv(got), want) {
					t.Errorf("%s: argv %q, %v; want %q", name, got, err, want)
				}
			}
		}
	}
}

func addFlag(argv []string, flag, effort string) []string {
	if effort == "" {
		return argv
	}
	return append(argv, flag, effort)
}

func normArgv(argv []string) []string {
	out := slices.Clone(argv)
	for i, a := range out {
		switch {
		case uuidPattern.MatchString(a):
			out[i] = "<uuid>"
		case opencodeID.MatchString(a):
			out[i] = "<opencode>"
		}
	}
	return out
}

func TestArgvUnknown(t *testing.T) {
	if _, err := Argv("/bin/gemini", Spec{Harness: "gemini"}, "fix it", "", ""); err == nil || !errors.Is(err, state.ErrInvalid) || err.Error() != `invalid: harness "gemini" has no launch command` {
		t.Fatalf("err = %v", err)
	}
	if !Prefills("opencode") || Prefills("claude") || Prefills("codex") {
		t.Fatal("only opencode pre-fills its prompt")
	}
}

func TestCodexDirMCP(t *testing.T) {
	if _, err := Argv("/bin/codex", Spec{"codex", "gpt-6-luna", "medium"}, "fix it", "relative/dir", ""); err == nil || err.Error() != `invalid: codex needs an absolute directory for --cd, not "relative/dir"` {
		t.Fatalf("relative dir err = %v", err)
	}
	set := writeCodexSet(t, `{"mcpServers":{"docs":{"url":"https://d.example/mcp","headers":{"X-Key":"${DOCS_KEY}"}}}}`)
	dir := filepath.Join(t.TempDir(), "my fleet")
	got, err := Argv("/bin/codex", Spec{"codex", "gpt-6-luna", "medium"}, "fix it", dir, set)
	want := append([]string{"/bin/codex", "--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", dir, "-m", "gpt-6-luna", "-c", "model_reasoning_effort=medium"},
		append(codexPairs("docs.enabled=true", `docs.url="https://d.example/mcp"`, `docs.env_http_headers={"X-Key"="DOCS_KEY"}`), "fix it")...)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("mcp argv = %q, %v; want %q", got, err, want)
	}
}
