package harness

import (
	"cmp"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestArgvPinsEveryHarness(t *testing.T) {
	type row struct {
		model, effort string
		dash          bool
		want          func(m, e, p, d string) []string
	}
	rows := map[string]row{
		"claude": {"sonnet", "low", false, func(m, e, p, _ string) []string {
			return append(addFlag([]string{"--dangerously-skip-permissions", "--session-id", "<uuid>", "--model", m}, "--effort", e), "--strict-mcp-config", p)
		}},
		"codex": {"gpt-6-luna", "medium", false, func(m, e, p, d string) []string {
			a := []string{"--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", d, "-m", m}
			if e != "" {
				a = append(a, "-c", "model_reasoning_effort="+e)
			}
			return append(a, p)
		}},
		"opencode": {"oc/m", "deep", false, func(_, _, p, _ string) []string {
			return []string{"--standalone", "--auto", "--session", "<opencode>", "--prompt", p}
		}},
		"agy": {"agy-m", "high", false, func(m, _, p, _ string) []string {
			return []string{"--model", m, "--dangerously-skip-permissions", "-i", p}
		}},
		"copilot": {"auto", "high", false, func(m, e, p, _ string) []string {
			return append(addFlag([]string{"--no-auto-update", "--model", m}, "--reasoning-effort", e), "--allow-all-tools", "--allow-all-paths", "--session-id", "<uuid>", "-i", p)
		}},
		"omp": {"o/d/m", "low", true, func(m, e, p, _ string) []string {
			return append(addFlag([]string{"--auto-approve", "--no-title", "--model", m}, "--thinking", e), "--", p)
		}},
		"commandcode": {"cmd-m", "high", false, func(m, e, p, _ string) []string {
			return append(addFlag([]string{"--yolo", "-t", "--skip-onboarding", "--no-auto-update", "--safe-mode", "-m", m}, "--effort", e), p)
		}},
	}
	const (
		empty = "invalid: prompt must not be empty"
		dash  = "invalid: prompt must not start with '-', or the harness reads it as a flag"
		nul   = "invalid: prompt must not contain NUL"
		over  = "invalid: prompt is 16385 bytes; luvus accepts at most 16384 per argument; shorten it, or write the long text to a file and make the prompt say to read that file"
	)
	long := strings.Repeat("x", 16384)
	ps := []struct{ name, prompt, err string }{
		{"plain", "@fix; $HOME `x` \"q\"\nline", ""},
		{"dash", "-p trick", dash},
		{"nul", "a\x00b", nul},
		{"empty", "", empty},
		{"blank", "  ", empty},
		{"max", long, ""},
		{"long", long + "x", over},
	}
	if len(rows) != len(state.Harnesses) {
		t.Errorf("the launch argv table has %d rows for %d harnesses", len(rows), len(state.Harnesses))
	}
	dir := filepath.Join(t.TempDir(), "my café")
	seen := map[string]bool{}
	for _, h := range state.Harnesses {
		r, ok := rows[h]
		if !ok {
			t.Errorf("harness %q has no launch argv row", h)
			continue
		}
		bin := "/bin/" + h
		for _, e := range []string{"", r.effort} {
			label := cmp.Or(e, "none")
			for _, p := range ps {
				name := h + "/" + p.name + "/effort=" + label
				got, err := Argv(bin, Spec{h, r.model, e}, p.prompt, dir, "")
				we := p.err
				if r.dash && p.name == "dash" {
					we = ""
				}
				if we != "" {
					if !errors.Is(err, state.ErrInvalid) || err.Error() != we || got != nil {
						t.Errorf("%s: argv %q err %v; want refusal %q", name, got, err, we)
					}
					continue
				}
				want := append([]string{bin}, r.want(r.model, e, p.prompt, dir)...)
				for i, a := range want {
					if (a == "<uuid>" || a == "<opencode>") && i < len(got) {
						if seen[got[i]] {
							t.Errorf("%s: session id %s repeats", name, got[i])
						}
						seen[got[i]] = true
					}
				}
				if err != nil || !slices.Equal(normArgv(got), want) {
					t.Errorf("%s: argv %q, %v; want %q", name, got, err, want)
				}
			}
		}
	}
}

func addFlag(a []string, f, e string) []string {
	if e != "" {
		a = append(a, f, e)
	}
	return a
}

func normArgv(a []string) []string {
	for i, s := range a {
		switch {
		case uuidPattern.MatchString(s):
			a[i] = "<uuid>"
		case opencodeID.MatchString(s):
			a[i] = "<opencode>"
		}
	}
	return a
}

func TestArgvUnknown(t *testing.T) {
	if _, err := Argv("/bin/gemini", Spec{Harness: "gemini"}, "fix it", "", ""); !errors.Is(err, state.ErrInvalid) || err.Error() != `invalid: harness "gemini" has no launch command` {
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
	dir := t.TempDir()
	got, err := Argv("/bin/codex", Spec{"codex", "gpt-6-luna", "medium"}, "fix it", dir, set)
	want := append([]string{"/bin/codex", "--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", dir, "-m", "gpt-6-luna", "-c", "model_reasoning_effort=medium"},
		append(codexPairs("docs.enabled=true", `docs.url="https://d.example/mcp"`, `docs.env_http_headers={"X-Key"="DOCS_KEY"}`), "fix it")...)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("mcp argv = %q, %v; want %q", got, err, want)
	}
}
