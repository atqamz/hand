package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

func TestMain(m *testing.M) {
	fakebin.Main(map[string]func([]string) int{"lister": fakeListerMain, "echoargs": echoArgsMain, "npm": fakeNpmMain})
	os.Exit(m.Run())
}

func hold() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, "hold")
	cmd.Stdout = os.Stdout
	if cmd.Start() == nil {
		fakebin.Append(fakebin.Params()["holders"], strconv.Itoa(cmd.Process.Pid))
	}
}

func held(args []string) bool {
	if len(args) != 1 || args[0] != "hold" {
		return false
	}
	time.Sleep(5 * time.Second)
	return true
}

func holders(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "holders")
	t.Cleanup(func() {
		b, _ := os.ReadFile(file)
		for _, f := range strings.Fields(string(b)) {
			pid, _ := strconv.Atoi(f)
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
				_, _ = p.Wait()
			}
		}
	})
	return file
}

func TestCheckDecidesBetweenAcceptWarnAndRefuse(t *testing.T) {
	cached := t.TempDir()
	if err := os.WriteFile(filepath.Join(cached, "models_cache.json"), []byte(cache), 0o644); err != nil {
		t.Fatal(err)
	}
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "models_cache.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	agyListed := seeded(t, Listing{Harness: "agy", Models: []Model{{Name: "gemini-3.8-flash-low", Source: SourceDiscovered}, {Name: "gemini-3.1-pro-high", Source: SourceDiscovered}}, Gone: []string{"gemini-2"}})
	agyFailed := seeded(t, Listing{Harness: "agy", Failed: &Failure{Reason: "agy is not signed in; run agy and sign in"}})
	agyNone := seeded(t)
	ocListed := seeded(t, Listing{Harness: "opencode", Models: []Model{
		{Name: "local/m2", Efforts: []string{"deep", "fast"}, Source: SourceDiscovered},
		{Name: "openrouter/meta/llama-3.1:free@v2 beta", Source: SourceDiscovered},
	}})
	copilotListed := seeded(t, Listing{Harness: "copilot", Models: []Model{
		{Name: "auto", Source: SourceDiscovered},
		{Name: "gpt-6-luna", Efforts: copilotEfforts, Source: SourceDiscovered, Unverified: true},
	}, Gone: []string{"gpt-5.5"}})
	ompListed := seeded(t, Listing{Harness: "omp", Models: []Model{
		{Name: "commandcode/deepseek/deepseek-v4.1-flash", Efforts: []string{"low", "high", "max"}, Source: SourceDiscovered},
		{Name: "commandcode/plain", Source: SourceDiscovered},
	}, Gone: []string{"commandcode/old"}})
	codexListed := seeded(t, Listing{Harness: "codex", Models: []Model{
		{Name: "gpt-6-luna", Efforts: []string{"low", "medium"}, Source: SourceBuiltin},
		{Name: "codex-auto-review", Efforts: []string{"low"}, Source: SourceBuiltin, Hidden: true},
	}, Gone: []string{"gpt-5.4"}})
	claudeListed := seeded(t, Listing{Harness: "claude", Models: []Model{
		{Name: "opus", Efforts: claudeEfforts, Source: SourceBuiltin},
		{Name: "acme-opus", Efforts: claudeEfforts, Source: SourceCustom, Unverified: true},
		{Name: "claude-opus-4-6", Efforts: []string{"low", "medium", "high", "max"}, Source: SourceBuiltin},
	}, Gone: []string{"old-gw"}})
	const (
		ok     = ""
		warn   = "warn"
		refuse = "refuse"
	)
	long := strings.Repeat("a", 201)
	rows := []struct {
		name string
		spec Spec
		env  Env
		kind string
		text string
	}{
		{"alias", Spec{"claude", "opus", "low"}, Env{}, ok, ""},
		{"alias with a window", Spec{"claude", "sonnet[1m]", "max"}, Env{}, ok, ""},
		{"claude id", Spec{"claude", "claude-opus-5-5", "xhigh"}, Env{}, ok, ""},
		{"claude id with a window", Spec{"claude", "claude-opus-4-6[1m]", "high"}, Env{}, ok, ""},
		{"gateway name", Spec{"claude", "acme-opus", "high"}, Env{}, warn, "claude model acme-opus is not an alias"},
		{"bedrock id", Spec{"claude", "us.anthropic.claude-opus-4-8", "high"}, Env{}, warn, "us.anthropic.claude-opus-4-8"},
		{"bedrock versioned id", Spec{"claude", "us.anthropic.claude-opus-5-5-v1:0", "high"}, Env{}, warn, "starting anyway"},
		{"arn", Spec{"claude", "arn:aws:bedrock:us-east-1:0:inference-profile/x", "high"}, Env{}, warn, "arn:aws:bedrock"},
		{"vertex id", Spec{"claude", "claude-sonnet-4-5@20250929", "high"}, Env{}, warn, "starting anyway"},
		{"provider prefix", Spec{"claude", "anthropic/claude-opus-4-8", "high"}, Env{}, warn, "starting anyway"},
		{"gateway prefix", Spec{"claude", "my-gateway/claude-opus-5-5", "high"}, Env{}, warn, "starting anyway"},
		{"opusplan", Spec{"claude", "opusplan", "high"}, Env{}, warn, "claude model opusplan"},
		{"best", Spec{"claude", "best", "high"}, Env{}, warn, "claude model best"},
		{"capitals", Spec{"claude", "Claude-Opus-5", "high"}, Env{}, warn, "starting anyway"},
		{"underscore", Spec{"claude", "claude-opus-4-8_v2", "high"}, Env{}, warn, "starting anyway"},
		{"other vendor", Spec{"claude", "glm-5", "high"}, Env{}, warn, "starting anyway"},
		{"unknown effort", Spec{"claude", "sonnet", "ultra"}, Env{}, warn, "effort ultra"},
		{"empty model", Spec{"claude", "", "low"}, Env{}, refuse, "claude model"},
		{"empty effort", Spec{"claude", "sonnet", ""}, Env{}, ok, ""},
		{"space", Spec{"claude", "my model", "low"}, Env{}, refuse, "claude model"},
		{"flag", Spec{"claude", "-x", "low"}, Env{}, refuse, "claude model"},
		{"nul", Spec{"claude", "a\x00b", "low"}, Env{}, refuse, "claude model"},
		{"newline", Spec{"claude", "a\nb", "low"}, Env{}, refuse, "claude model"},
		{"tab", Spec{"claude", "a\tb", "low"}, Env{}, refuse, "claude model"},
		{"escape", Spec{"claude", "a\x1b[31m", "low"}, Env{}, refuse, "claude model"},
		{"quote", Spec{"claude", `a"b`, "low"}, Env{}, refuse, "claude model"},
		{"semicolon", Spec{"claude", "a;b", "low"}, Env{}, refuse, "claude model"},
		{"dollar", Spec{"claude", "$HOME", "low"}, Env{}, refuse, "claude model"},
		{"backtick", Spec{"claude", "a`b", "low"}, Env{}, refuse, "claude model"},
		{"too long", Spec{"claude", long, "low"}, Env{}, refuse, "claude model"},
		{"effort with a space", Spec{"claude", "sonnet", "very high"}, Env{}, refuse, "claude effort"},
		{"effort with a flag", Spec{"claude", "sonnet", "--max"}, Env{}, refuse, "claude effort"},
		{"effort with a newline", Spec{"claude", "sonnet", "low\n"}, Env{}, refuse, "claude effort"},
		{"unknown harness", Spec{"gemini", "x", "low"}, Env{}, refuse, `harness "gemini"`},
		{"no harness", Spec{}, Env{}, refuse, "harness"},

		{"codex listed", Spec{"codex", "gpt-6-luna", "low"}, Env{CodexHome: cached}, ok, ""},
		{"codex unlisted", Spec{"codex", "acme-coder-1", "low"}, Env{CodexHome: cached}, warn, "codex model acme-coder-1 is not in codex's model list"},
		{"codex effort not listed", Spec{"codex", "gpt-5.5", "low"}, Env{CodexHome: cached}, warn, "codex model gpt-5.5 lists efforts high, not low"},
		{"codex without a cache", Spec{"codex", "gpt-6-luna", "low"}, Env{CodexHome: t.TempDir()}, warn, "no model list yet; run `hand models --refresh codex`"},
		{"codex with a broken cache", Spec{"codex", "gpt-6-luna", "low"}, Env{CodexHome: broken}, warn, "no model list yet"},
		{"codex detected", Spec{"codex", "gpt-6-luna", "medium"}, codexListed, ok, ""},
		{"codex detected effort", Spec{"codex", "gpt-6-luna", "max"}, codexListed, warn, "lists efforts low, medium, not max"},
		{"codex hidden model", Spec{"codex", "codex-auto-review", "low"}, codexListed, ok, ""},
		{"codex vanished", Spec{"codex", "gpt-5.4", "low"}, codexListed, warn, "model gpt-5.4 is no longer listed by codex"},
		{"claude detected custom", Spec{"claude", "acme-opus", "max"}, claudeListed, ok, ""},
		{"claude detected effort", Spec{"claude", "claude-opus-4-6", "xhigh"}, claudeListed, warn, "effort xhigh is not one of low, medium, high, max"},
		{"claude vanished", Spec{"claude", "old-gw", "low"}, claudeListed, warn, "model old-gw is no longer listed by claude"},
		{"claude absent from the list", Spec{"claude", "acme-sonnet", "low"}, claudeListed, warn, "claude model acme-sonnet is not an alias"},
		{"codex empty model", Spec{"codex", "", "low"}, Env{CodexHome: cached}, refuse, "codex model"},
		{"codex empty effort", Spec{"codex", "gpt-6-luna", ""}, Env{CodexHome: cached}, ok, ""},
		{"codex model with a space", Spec{"codex", "gpt 6", "low"}, Env{CodexHome: cached}, refuse, "codex model"},
		{"codex flag model", Spec{"codex", "--oss", "low"}, Env{CodexHome: cached}, refuse, "codex model"},
		{"codex effort with an equals sign", Spec{"codex", "gpt-6-luna", "low=1"}, Env{CodexHome: cached}, refuse, "codex effort"},
		{"codex custom effort", Spec{"codex", "gpt-6-luna", "ultra"}, Env{CodexHome: cached}, warn, "lists efforts low, medium, not ultra"},

		{"agy listed", Spec{"agy", "gemini-3.1-pro-high", ""}, agyListed, ok, ""},
		{"agy unlisted", Spec{"agy", "gemini-9", ""}, agyListed, warn, "agy model gemini-9 is not in `agy models`"},
		{"agy vanished", Spec{"agy", "gemini-2", ""}, agyListed, warn, "model gemini-2 is no longer listed by agy"},
		{"agy listing failed", Spec{"agy", "gemini-9", ""}, agyFailed, warn, "agy is not signed in"},
		{"agy no list yet", Spec{"agy", "gemini-9", ""}, agyNone, warn, "agy model gemini-9 could not be checked: no model list yet"},
		{"agy effort", Spec{"agy", "gemini-3.8-flash-low", "high"}, agyListed, refuse, "agy names the effort in its model id"},
		{"agy empty model", Spec{"agy", "", ""}, agyListed, refuse, "agy model"},
		{"agy model with a space", Spec{"agy", "gemini 3", ""}, agyListed, refuse, "agy model"},

		{"copilot auto", Spec{"copilot", "auto", ""}, Env{}, ok, ""},
		{"copilot auto with a list", Spec{"copilot", "auto", ""}, copilotListed, ok, ""},
		{"copilot auto with an effort", Spec{"copilot", "auto", "high"}, copilotListed, warn, "copilot model auto takes no effort"},
		{"copilot listed", Spec{"copilot", "gpt-6-luna", "xhigh"}, copilotListed, ok, ""},
		{"copilot listed without an effort", Spec{"copilot", "gpt-6-luna", ""}, copilotListed, ok, ""},
		{"copilot unlisted", Spec{"copilot", "acme-coder-1", ""}, copilotListed, warn, "copilot model acme-coder-1 is not in `copilot help config`"},
		{"copilot vanished", Spec{"copilot", "gpt-5.5", ""}, copilotListed, warn, "model gpt-5.5 is no longer listed by copilot"},
		{"copilot effort not offered", Spec{"copilot", "gpt-6-luna", "ultra"}, copilotListed, warn, "effort ultra is not one of none, minimal, low, medium, high, xhigh, max"},
		{"copilot effort not offered without a list", Spec{"copilot", "gpt-6-luna", "ultra"}, agyNone, warn, "effort ultra is not one of"},
		{"copilot auto with a bad effort", Spec{"copilot", "auto", "ultra"}, copilotListed, warn, "effort ultra is not one of"},
		{"copilot no list yet", Spec{"copilot", "gpt-6-luna", ""}, agyNone, warn, "copilot model gpt-6-luna could not be checked: no model list yet; run `hand models --refresh copilot`"},
		{"copilot bad effort", Spec{"copilot", "auto", "High"}, Env{}, refuse, "copilot effort"},
		{"copilot empty model", Spec{"copilot", "", ""}, Env{}, refuse, "copilot model"},

		{"omp listed", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", "low"}, ompListed, ok, ""},
		{"omp listed without an effort", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", ""}, ompListed, ok, ""},
		{"omp selector with three parts", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", "max"}, ompListed, ok, ""},
		{"omp thinking the model does not list", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", "medium"}, ompListed, ok, ""},
		{"omp thinking auto", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", "auto"}, ompListed, ok, ""},
		{"omp null thinking", Spec{"omp", "commandcode/plain", "high"}, ompListed, ok, ""},
		{"omp thinking omp rejects", Spec{"omp", "commandcode/plain", "ultra"}, ompListed, warn, "thinking level ultra is not one of off, minimal, low, medium, high, xhigh, max, auto"},
		{"omp unlisted", Spec{"omp", "commandcode/nope", "low"}, ompListed, warn, "omp model commandcode/nope is not in `omp models --json`"},
		{"omp vanished", Spec{"omp", "commandcode/old", ""}, ompListed, warn, "model commandcode/old is no longer listed by omp"},
		{"omp no list yet", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", ""}, agyNone, warn, "no model list yet; run `hand models --refresh omp`"},
		{"omp empty model", Spec{"omp", "", ""}, ompListed, refuse, "omp model"},
		{"omp model with a space", Spec{"omp", "commandcode/a b", "low"}, ompListed, refuse, "omp model"},
		{"omp bad effort", Spec{"omp", "commandcode/plain", "High"}, ompListed, refuse, "omp effort"},

		{"opencode bare", Spec{Harness: "opencode"}, Env{}, ok, ""},
		{"opencode model with a variant", Spec{"opencode", "local/m2", "deep"}, ocListed, ok, ""},
		{"opencode model without a variant", Spec{"opencode", "local/m2", ""}, ocListed, ok, ""},
		{"opencode id with slashes, colon, at and space", Spec{"opencode", "openrouter/meta/llama-3.1:free@v2 beta", "thinking"}, ocListed, ok, ""},
		{"opencode variant not offered", Spec{"opencode", "local/m2", "thinking"}, ocListed, warn, "opencode model local/m2 lists variants deep, fast, not thinking"},
		{"opencode default variant", Spec{"opencode", "local/m2", "default"}, ocListed, ok, ""},
		{"opencode unlisted", Spec{"opencode", "local/m9", "deep"}, ocListed, warn, "opencode model local/m9 is not in `opencode models`"},
		{"opencode no list yet", Spec{"opencode", "local/m2", ""}, agyNone, warn, "opencode model local/m2 could not be checked: no model list yet"},
		{"opencode hash in the model", Spec{"opencode", "local/m2#deep", ""}, ocListed, refuse, "opencode model"},
		{"opencode no provider", Spec{"opencode", "m2", ""}, ocListed, refuse, "provider/id"},
		{"opencode empty id", Spec{"opencode", "local/", ""}, ocListed, refuse, "provider/id"},
		{"opencode empty provider", Spec{"opencode", "/m2", ""}, ocListed, refuse, "provider/id"},
		{"opencode newline in the id", Spec{"opencode", "local/m\n2", ""}, ocListed, refuse, "provider/id"},
		{"opencode provider key with at and colon", Spec{"opencode", "my.prov@x:1/id", ""}, ocListed, warn, "is not in `opencode models`"},
		{"opencode model of 200 characters", Spec{"opencode", "local/" + strings.Repeat("m", 194), ""}, ocListed, warn, "is not in `opencode models`"},
		{"opencode model of 200 multibyte characters", Spec{"opencode", "local/" + strings.Repeat("é", 194), ""}, ocListed, warn, "is not in `opencode models`"},
		{"opencode model of 201 characters", Spec{"opencode", "local/" + strings.Repeat("m", 195), ""}, ocListed, refuse, "1 to 200 characters"},
		{"opencode model of 201 multibyte characters", Spec{"opencode", "local/" + strings.Repeat("é", 195), ""}, ocListed, refuse, "1 to 200 characters"},
		{"opencode variant with a space", Spec{"opencode", "local/m2", "very deep"}, ocListed, refuse, "opencode variant"},
		{"opencode variant without a model", Spec{"opencode", "", "high"}, ocListed, refuse, "variant of a model"},
	}
	for _, row := range rows {
		got, err := Check(row.spec, row.env)
		switch {
		case row.kind == refuse && (!errors.Is(err, state.ErrInvalid) || got.Text != "" || !strings.Contains(err.Error(), row.text)):
			t.Errorf("%s: warn %q, err %v; want a refusal naming %q", row.name, got.Text, err, row.text)
		case row.kind == warn && (err != nil || !strings.Contains(got.Text, row.text) || !strings.HasSuffix(got.Text, "starting anyway") || !strings.Contains(got.Text, row.spec.Harness) || !strings.Contains(got.Text, strings.TrimSpace(row.spec.Model))):
			t.Errorf("%s: warn %q, err %v; want a warning naming %q", row.name, got.Text, err, row.text)
		case row.kind == ok && (err != nil || got.Text != ""):
			t.Errorf("%s: warn %q, err %v; want a clean pass", row.name, got.Text, err)
		}
	}
}

func TestCheckSaysWhenItCouldNotReadTheModelList(t *testing.T) {
	codexCache := t.TempDir()
	if err := os.WriteFile(filepath.Join(codexCache, "models_cache.json"), []byte(cache), 0o644); err != nil {
		t.Fatal(err)
	}
	claudeListed := seeded(t, Listing{Harness: "claude", Models: []Model{{Name: "acme-opus", Source: SourceCustom, Unverified: true}}})
	for _, row := range []struct {
		name   string
		spec   Spec
		env    Env
		text   string
		unread bool
	}{
		{"claude without its list", Spec{"claude", "gpt-6-luna", "high"}, seeded(t), "is not an alias", true},
		{"claude with its list", Spec{"claude", "gpt-6-luna", "high"}, claudeListed, "is not an alias", false},
		{"claude with its list and a name in it", Spec{"claude", "acme-opus", "high"}, claudeListed, "", false},
		{"codex without its cache", Spec{"codex", "gpt-6-luna", "low"}, Env{CodexHome: t.TempDir()}, "could not be checked", true},
		{"codex with its cache", Spec{"codex", "acme-coder-1", "low"}, Env{CodexHome: codexCache}, "is not in codex's model list", false},
		{"opencode without its list", Spec{"opencode", "local/m2", "deep"}, seeded(t), "could not be checked", true},
		{"agy without its list", Spec{"agy", "gemini-9", ""}, seeded(t), "could not be checked", true},
		{"omp without its list", Spec{"omp", "commandcode/plain", ""}, seeded(t), "could not be checked", true},
	} {
		got, err := Check(row.spec, row.env)
		if err != nil {
			t.Fatalf("%s: %v", row.name, err)
		}
		if !strings.Contains(got.Text, row.text) || got.Unread != row.unread {
			t.Fatalf("%s: warn %+v, want %q unread=%v", row.name, got, row.text, row.unread)
		}
	}
}

func TestCodexHome(t *testing.T) {
	env := map[string]string{"HOME": "/home/me"}
	getenv := func(k string) string { return env[k] }
	if got := CodexHome(getenv); got != filepath.Join("/home/me", ".codex") {
		t.Fatalf("default = %s", got)
	}
	env["CODEX_HOME"] = "/c"
	if got := CodexHome(getenv); got != "/c" {
		t.Fatalf("override = %s", got)
	}
}

func TestArgvIsExact(t *testing.T) {
	c, err := Argv("/bin/claude", Spec{"claude", "sonnet", "low"}, "fix it", "", "")
	if err != nil || len(c) != 10 || !uuidPattern.MatchString(c[3]) || !slices.Equal(slices.Concat(c[:3], c[4:]), []string{"/bin/claude", "--dangerously-skip-permissions", "--session-id", "--model", "sonnet", "--effort", "low", "--strict-mcp-config", "fix it"}) {
		t.Fatalf("claude argv = %q, %v", c, err)
	}
	for _, dir := range spacedDirs(t) {
		x, err := Argv("/bin/codex", Spec{"codex", "gpt-6-luna", "medium"}, "fix it", dir, "")
		if err != nil || !slices.Equal(x, []string{"/bin/codex", "--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", dir, "-m", "gpt-6-luna", "-c", "model_reasoning_effort=medium", "fix it"}) {
			t.Fatalf("codex argv = %q, %v", x, err)
		}
	}
	if _, err := Argv("/bin/codex", Spec{"codex", "gpt-6-luna", "medium"}, "fix it", "relative/dir", ""); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("relative dir err = %v", err)
	}
	set := filepath.Join(t.TempDir(), "web.json")
	if err := os.WriteFile(set, []byte(`{"mcpServers":{"docs":{"url":"https://d.example/mcp","headers":{"X-Key":"${DOCS_KEY}"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mcpDir := spacedDirs(t)[0]
	wantMCP := []string{"/bin/codex", "--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", mcpDir, "-m", "gpt-6-luna", "-c", "model_reasoning_effort=medium",
		"-c", "mcp_servers.docs.enabled=true", "-c", `mcp_servers.docs.url="https://d.example/mcp"`, "-c", `mcp_servers.docs.env_http_headers={"X-Key"="DOCS_KEY"}`, "fix it"}
	if x, err := Argv("/bin/codex", Spec{"codex", "gpt-6-luna", "medium"}, "fix it", mcpDir, set); err != nil || !slices.Equal(x, wantMCP) {
		t.Fatalf("codex mcp argv = %q, %v", x, err)
	}
	if err := CheckMCPSet("codex", set); err != nil {
		t.Fatalf("CheckMCPSet = %v", err)
	}
	for _, bad := range []string{"", "  ", "-p trick", "a\x00b", strings.Repeat("x", MaxPromptBytes+1)} {
		if _, err := Argv("/bin/claude", Spec{"claude", "sonnet", "low"}, bad, "", ""); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("prompt %.10q err = %v", bad, err)
		}
	}
}

func TestArgvLeavesAnEmptyEffortToTheHarness(t *testing.T) {
	c, err := Argv("/bin/claude", Spec{"claude", "opus", ""}, "fix it", "", "")
	if want := []string{"/bin/claude", "--dangerously-skip-permissions", "--session-id", c[3], "--model", "opus", "--strict-mcp-config", "fix it"}; err != nil || len(c) != len(want) || !slices.Equal(c, want) {
		t.Fatalf("claude argv = %q, %v", c, err)
	}
	for _, dir := range spacedDirs(t) {
		x, err := Argv("/bin/codex", Spec{"codex", "gpt-6-luna", ""}, "fix it", dir, "")
		if want := []string{"/bin/codex", "--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", dir, "-m", "gpt-6-luna", "fix it"}; err != nil || !slices.Equal(x, want) {
			t.Fatalf("codex argv = %q, %v", x, err)
		}
	}
	if _, err := Check(Spec{"claude", "opus", "Very High"}, Env{}); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("bad effort err = %v", err)
	}
	if _, err := Check(Spec{"codex", "gpt-6-luna", "low=1"}, Env{CodexHome: t.TempDir()}); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("bad codex effort err = %v", err)
	}
}

func TestOpencodeStartsBare(t *testing.T) {
	if _, err := Check(Spec{Harness: "opencode"}, Env{CodexHome: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
}

func TestOpencodeArgvPrefillsThePrompt(t *testing.T) {
	o, err := Argv("/usr/bin/opencode", Spec{Harness: "opencode"}, "fix it", "", "")
	if err != nil || len(o) != 7 || !slices.Equal(o[:4], []string{"/usr/bin/opencode", "--standalone", "--auto", "--session"}) || !opencodeID.MatchString(o[4]) || !slices.Equal(o[5:], []string{"--prompt", "fix it"}) {
		t.Fatalf("opencode argv = %q, %v", o, err)
	}
	if _, err := Argv("/bin/gemini", Spec{Harness: "gemini"}, "fix it", "", ""); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("unknown harness argv err = %v", err)
	}
	if !Prefills("opencode") || Prefills("claude") || Prefills("codex") {
		t.Fatal("only opencode pre-fills its prompt")
	}
}

func TestCopilotArgvIsExact(t *testing.T) {
	for _, tc := range []struct {
		effort string
		pre    []string
	}{
		{"", []string{"/bin/copilot", "--no-auto-update", "--model", "auto", "--allow-all-tools", "--allow-all-paths", "--session-id"}},
		{"high", []string{"/bin/copilot", "--no-auto-update", "--model", "auto", "--reasoning-effort", "high", "--allow-all-tools", "--allow-all-paths", "--session-id"}},
	} {
		got, err := Argv("/bin/copilot", Spec{"copilot", "auto", tc.effort}, "brief", "", "")
		n := len(tc.pre)
		if err != nil || len(got) != n+3 || !slices.Equal(got[:n], tc.pre) || !uuidPattern.MatchString(got[n]) || !slices.Equal(got[n+1:], []string{"-i", "brief"}) {
			t.Fatalf("effort %q: argv = %q, %v", tc.effort, got, err)
		}
		again, _ := Argv("/bin/copilot", Spec{"copilot", "auto", tc.effort}, "brief", "", "")
		if again[n] == got[n] {
			t.Fatalf("two launches share the session id %s", got[n])
		}
	}
}

func TestCopilotStartsWorkersOnly(t *testing.T) {
	spec := Spec{Harness: "copilot", Model: "auto"}
	for _, resume := range []bool{false, true} {
		if _, err := SupervisorArgv("/bin/copilot", spec, "", "You are supervisor s1", "", resume); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "run the supervisor on claude, codex, opencode, agy, omp or commandcode") {
			t.Fatalf("resume %v: err = %v", resume, err)
		}
	}
	for _, name := range []string{"agy", "omp", "commandcode"} {
		if err := CheckSupervisor(Spec{Harness: name}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestOmpArgvIsExact(t *testing.T) {
	for _, tc := range []struct {
		effort string
		want   []string
	}{
		{"low", []string{"/bin/omp", "--auto-approve", "--no-title", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--thinking", "low", "--", "brief"}},
		{"", []string{"/bin/omp", "--auto-approve", "--no-title", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--", "brief"}},
	} {
		got, err := Argv("/bin/omp", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", tc.effort}, "brief", "", "")
		if err != nil || !slices.Equal(got, tc.want) {
			t.Fatalf("effort %q: argv = %q, %v", tc.effort, got, err)
		}
	}
}

func TestOmpPromptIsNeverReadAsAFileOrFlag(t *testing.T) {
	for _, prompt := range []string{"@types/node: upgrade the typings.", "-not-a-flag: say ok"} {
		got, err := Argv("/bin/omp", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", "low"}, prompt, "", "")
		want := []string{"/bin/omp", "--auto-approve", "--no-title", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--thinking", "low", "--", prompt}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("prompt %q: argv = %q, %v", prompt, got, err)
		}
	}
}

func TestAgyArgvIsExact(t *testing.T) {
	got, err := Argv("/bin/agy", Spec{"agy", "gemini-3.8-flash-low", ""}, "brief", "", "")
	if want := []string{"/bin/agy", "--model", "gemini-3.8-flash-low", "--dangerously-skip-permissions", "-i", "brief"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("argv = %q, %v", got, err)
	}
}

func TestResolvesAnAliasToItsServedId(t *testing.T) {
	for _, c := range []struct {
		requested, served string
		want              bool
	}{
		{"sonnet", "claude-sonnet-5-5", true},
		{"sonnet[1m]", "claude-sonnet-5-5", true},
		{"haiku", "claude-haiku-4-5-20251001", true},
		{"claude-sonnet-5-5", "claude-sonnet-5-5", true},
		{"claude-sonnet-5-5[1m]", "claude-sonnet-5-5", true},
		{"opus", "claude-sonnet-5-5", false},
		{"claude-opus-5-5", "claude-sonnet-5-5", false},
		{"default", "claude-sonnet-5-5", false},
		{"opus", "claude-opusx-5-5", false},
		{"", "claude-sonnet-5-5", false},
		{"opusplan", "claude-opus-5-5", true},
		{"opusplan", "claude-sonnet-5-5", true},
		{"opusplan", "claude-haiku-4-5-20251001", false},
		{"claude-sonnet-4-5", "claude-sonnet-4-5-20250929", true},
		{"claude-sonnet-4-5", "claude-sonnet-4-5-1", false},
		{"claude-sonnet-4", "claude-sonnet-4-5-20250929", false},
		{"haiku", "claude-3-5-haiku-20241022", true},
		{"sonnet", "claude-3-7-sonnet-20250219", true},
		{"opus", "claude-3-opus-20240229", true},
		{"opus", "claude-3-5-haiku-20241022", false},
		{"opus", "claude-opus-5-5[1m]", false},
		{"opus[1m]", "claude-opus-5-5[1m]", true},
		{"claude-opus-5-5", "claude-opus-5-5[1m]", false},
	} {
		if got := Resolves(c.requested, c.served); got != c.want {
			t.Errorf("Resolves(%q, %q) = %v, want %v", c.requested, c.served, got, c.want)
		}
	}
}

func TestValidServedRefusesWhatCheckRefuses(t *testing.T) {
	for _, c := range []struct {
		model, effort string
		want          bool
	}{
		{"claude-sonnet-5-5", "high", true},
		{"claude-opus-5-5[1m]", "", true},
		{"GLM 4.6", "", false},
		{"claude-sonnet-4-5 (via proxy)", "", false},
		{"-claude", "", false},
		{"", "", false},
		{"claude-sonnet-5-5", "High", false},
		{"claude-sonnet-5-5", "a b", false},
	} {
		if got := ValidServed(c.model, c.effort); got != c.want {
			t.Errorf("ValidServed(%q, %q) = %v, want %v", c.model, c.effort, got, c.want)
		}
	}
}
