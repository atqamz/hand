package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/toon"
)

func writeSets(t *testing.T, fx *attemptFixture, names ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(fx.h.home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(fx.h.home, "mcp", n+".json"), []byte(`{"mcpServers":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func startClaude(fx *attemptFixture, extra ...string) string {
	args := append([]string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low"}, extra...)
	return fx.h.ok(append(args, "--prompt-file", fx.brief, "t1")...)
}

func mcpConfigArg(t *testing.T, fx *attemptFixture) string {
	t.Helper()
	for _, arg := range dropSession(t, fx.rt.lastCreate().Command) {
		if strings.HasPrefix(arg, "--mcp-config=") {
			return strings.TrimPrefix(arg, "--mcp-config=")
		}
	}
	return ""
}

func stopClean(fx *attemptFixture, id string) {
	fx.h.ok("attempt", "stop", id)
	fx.h.ok("attempt", "clean", id)
}

func TestMCPDefaultCommandShowsSetsAndClears(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	writeSets(t, fx, "web", "browser")
	if out := fx.h.ok("mcp", "default"); !strings.Contains(out, "default:") || strings.Contains(out, "web") {
		t.Fatalf("fresh show = %q", out)
	}
	if out := fx.h.ok("mcp", "default", "web"); !strings.Contains(out, "default: web\nstatus: set\n") {
		t.Fatalf("set = %q", out)
	}
	if out := fx.h.ok("mcp", "default", "web"); !strings.Contains(out, "status: unchanged\n") {
		t.Fatalf("again = %q", out)
	}
	if out := fx.h.ok("mcp", "default", "--project", "app", "none"); !strings.Contains(out, "project: app\ndefault: none\nstatus: set\n") {
		t.Fatalf("project set = %q", out)
	}
	show := fx.h.ok("mcp", "default")
	if !strings.Contains(show, "default: web\n") || !strings.Contains(show, "app,none") {
		t.Fatalf("show = %q", show)
	}
	if out := fx.h.ok("mcp", "default", "--project", "app", "--clear"); !strings.Contains(out, "status: cleared\n") {
		t.Fatalf("project clear = %q", out)
	}
	if out := fx.h.ok("mcp", "default", "--clear"); !strings.Contains(out, "default: \nstatus: cleared\n") && !strings.Contains(out, "status: cleared\n") {
		t.Fatalf("clear = %q", out)
	}
	if show := fx.h.ok("mcp", "default"); strings.Contains(show, "web") || strings.Contains(show, "app") {
		t.Fatalf("show after clears = %q", show)
	}
}

func TestMCPDefaultCommandRefusals(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	for name, c := range map[string]struct {
		args []string
		code int
		want string
	}{
		"missing set":     {[]string{"mcp", "default", "web"}, 2, "no set mcp/web.json; create it first"},
		"missing project": {[]string{"mcp", "default", "--project", "app", "web"}, 2, "no set mcp/web.json"},
		"bad name":        {[]string{"mcp", "default", "../x"}, 2, "mcp default"},
		"upper":           {[]string{"mcp", "default", "Web"}, 2, "mcp default"},
		"unknown project": {[]string{"mcp", "default", "--project", "nope", "none"}, 3, "nope"},
		"two args":        {[]string{"mcp", "default", "a", "b"}, 2, "give one set name"},
		"clear and set":   {[]string{"mcp", "default", "--clear", "none"}, 2, "not both"},
		"project only":    {[]string{"mcp", "default", "--project", "app"}, 2, "--project needs a set name"},
	} {
		_, errOut, code := fx.h.run(c.args...)
		if code != c.code || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: code=%d stderr=%q", name, code, errOut)
		}
	}
	if show := fx.h.ok("mcp", "default"); strings.Contains(show, "app") {
		t.Fatalf("a refused write changed the defaults: %q", show)
	}
}

func TestMCPDefaultPrecedenceEndToEnd(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	writeSets(t, fx, "fleetset", "projset", "flagset")
	path := func(n string) string { return realPath(t, filepath.Join(fx.h.home, "mcp", n+".json")) }

	if out := startClaude(fx); strings.Contains(out, "mcp:") || mcpConfigArg(t, fx) != "" {
		t.Fatalf("no default: out=%q argv=%q", out, fx.rt.lastCreate().Command)
	}
	stopClean(fx, "a1")

	fx.h.ok("mcp", "default", "fleetset")
	out := startClaude(fx)
	if want := "mcp: " + toon.Value("fleetset (fleet default)") + "\n"; !strings.Contains(out, want) {
		t.Fatalf("fleet receipt = %q", out)
	}
	if got := mcpConfigArg(t, fx); got != path("fleetset") {
		t.Fatalf("fleet default config = %q", got)
	}
	argv := dropSession(t, fx.rt.lastCreate().Command)
	if !slices.Contains(argv, "--strict-mcp-config") {
		t.Fatalf("argv = %q", argv)
	}
	if show := fx.h.ok("attempt", "show", "a2"); !strings.Contains(show, "mcp_set: fleetset\n") {
		t.Fatalf("show = %q", show)
	}
	stopClean(fx, "a2")

	fx.h.ok("mcp", "default", "--project", "app", "projset")
	out = startClaude(fx)
	if want := "mcp: " + toon.Value("projset (project default)") + "\n"; !strings.Contains(out, want) {
		t.Fatalf("project receipt = %q", out)
	}
	if got := mcpConfigArg(t, fx); got != path("projset") {
		t.Fatalf("project default config = %q", got)
	}
	stopClean(fx, "a3")

	out = startClaude(fx, "--mcp", "flagset")
	if strings.Contains(out, "default)") {
		t.Fatalf("flag receipt names a default: %q", out)
	}
	if got := mcpConfigArg(t, fx); got != path("flagset") {
		t.Fatalf("flag config = %q", got)
	}
	stopClean(fx, "a4")

	out = startClaude(fx, "--mcp", "none")
	if mcpConfigArg(t, fx) != "" || strings.Contains(out, "default)") {
		t.Fatalf("flag none: out=%q argv=%q", out, fx.rt.lastCreate().Command)
	}
	if !slices.Contains(dropSession(t, fx.rt.lastCreate().Command), "--strict-mcp-config") {
		t.Fatalf("flag none lacks strict mode")
	}
	stopClean(fx, "a5")

	fx.h.ok("mcp", "default", "--project", "app", "none")
	out = startClaude(fx)
	if want := "mcp: " + toon.Value("none (project default)") + "\n"; !strings.Contains(out, want) {
		t.Fatalf("project none receipt = %q", out)
	}
	if got := mcpConfigArg(t, fx); got != "" {
		t.Fatalf("project none config = %q", got)
	}
	if !slices.Contains(dropSession(t, fx.rt.lastCreate().Command), "--strict-mcp-config") {
		t.Fatalf("project none lacks strict mode")
	}
	stopClean(fx, "a6")

	fx.h.ok("mcp", "default", "--project", "app", "--clear")
	startClaude(fx)
	if got := mcpConfigArg(t, fx); got != path("fleetset") {
		t.Fatalf("after project clear config = %q", got)
	}

	stopClean(fx, "a7")
	writeCodexSet(t, fx, "cfleet", `{"mcpServers":{"b":{"url":"http://127.0.0.1:9/b"},"a":{"url":"http://127.0.0.1:9/a"}}}`)
	writeCodexSet(t, fx, "cproj", `{"mcpServers":{"p":{"command":"ptool"}}}`)
	fx.h.ok("mcp", "default", "cfleet")
	codexShow := func(wantReceipt, wantShow string) {
		t.Helper()
		out := startCodex(fx)
		ref := regexp.MustCompile(`attempt: (a\d+)\n`).FindStringSubmatch(out)
		if ref == nil || !strings.Contains(out, "mcp: "+toon.Value(wantReceipt)+"\n") {
			t.Fatalf("codex receipt = %q, want %q", out, wantReceipt)
		}
		show := fx.h.ok("attempt", "show", ref[1])
		if !strings.Contains(show, "mcp: "+toon.Value(wantShow)+"\n") || strings.Contains(show, "mcp_set") {
			t.Fatalf("codex show = %q, want %q", show, wantShow)
		}
		stopClean(fx, ref[1])
	}
	codexShow("cfleet (fleet default)", "codex overrides (servers a, b)")
	fx.h.ok("mcp", "default", "--project", "app", "cproj")
	codexShow("cproj (project default)", "codex overrides (servers p)")
}

func TestMCPDefaultContinueResolvesAgain(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	writeSets(t, fx, "web", "other")
	fx.h.ok("mcp", "default", "web")
	startClaude(fx)
	stopClean(fx, "a1")
	fx.h.ok("mcp", "default", "other")
	fx.h.ok("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if got := mcpConfigArg(t, fx); got != realPath(t, filepath.Join(fx.h.home, "mcp", "other.json")) {
		t.Fatalf("continue config = %q", got)
	}
	if show := fx.h.ok("attempt", "show", "a2"); !strings.Contains(show, "mcp_set: other\n") {
		t.Fatalf("show = %q", show)
	}
	stopClean(fx, "a2")
	fx.h.ok("mcp", "default", "--clear")
	fx.h.ok("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if got := mcpConfigArg(t, fx); got != "" {
		t.Fatalf("continue after clear config = %q", got)
	}
}

func TestMCPDefaultAppliesOnCodexAndRefusesWithoutAMode(t *testing.T) {
	setWait(t, cli.PrefillWait, 600*time.Millisecond)
	fx := newAttemptFixture(t)
	writeCodexSet(t, fx, "web", codexSetBody)
	fx.h.ok("mcp", "default", "web")
	out := startCodex(fx)
	if want := "mcp: " + toon.Value("web (fleet default)") + "\n"; !strings.Contains(out, want) || strings.Contains(out, "not applied") {
		t.Fatalf("out = %q", out)
	}
	if !slices.Contains(fx.rt.lastCreate().Command, `mcp_servers.docs.url="http://127.0.0.1:9/mcp"`) || !slices.Contains(wrapperFlags(t, fx), "--codex-mcp") {
		t.Fatalf("codex command = %q", fx.rt.lastSent().Command)
	}
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "mcp: "+toon.Value("codex overrides (servers docs, tools)")+"\n") || strings.Contains(show, "mcp_set") {
		t.Fatalf("show = %q", show)
	}
	stopClean(fx, "a1")

	fx.h.ok("mcp", "default", "none")
	out = startCodex(fx)
	if want := "mcp: " + toon.Value("none (fleet default)") + "\n"; !strings.Contains(out, want) {
		t.Fatalf("none receipt = %q", out)
	}
	for _, arg := range fx.rt.lastCreate().Command {
		if strings.Contains(arg, "mcp_servers") {
			t.Fatalf("none default argv = %q", fx.rt.lastCreate().Command)
		}
	}
	if !slices.Contains(wrapperFlags(t, fx), "--codex-mcp") {
		t.Fatalf("none default wrapper = %q", fx.rt.lastSent().Command)
	}
	stopClean(fx, "a2")

	creates := len(fx.rt.creates)
	for _, h := range [][]string{
		{"opencode"},
		{"agy", "--model", "gemini-3.8-flash-low"},
		{"copilot", "--model", "auto"},
		{"omp", "--model", "m"},
	} {
		for _, set := range []string{"web", "none"} {
			fx.h.ok("mcp", "default", set)
			_, errOut, code := fx.h.run(append(append([]string{"attempt", "start", "--harness"}, h...), "--prompt-file", fx.brief, "t1")...)
			want := `fleet: default set "` + set + `" cannot apply: ` + h[0] + ` has no strict MCP mode; fix: hand mcp default --clear`
			if code != 2 || !strings.Contains(errOut, want) {
				t.Fatalf("%s default %s: code=%d stderr=%q", h[0], set, code, errOut)
			}
		}
	}
	fx.h.ok("mcp", "default", "--project", "app", "web")
	_, errOut, code := fx.h.run("attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1")
	if want := `project app: default set "web" cannot apply: opencode has no strict MCP mode; fix: hand mcp default --project app --clear`; code != 2 || !strings.Contains(errOut, want) {
		t.Fatalf("project: code=%d stderr=%q", code, errOut)
	}
	if len(fx.rt.creates) != creates {
		t.Fatal("a pane was created")
	}
	if _, _, code := fx.h.run("attempt", "show", "a3"); code == 0 {
		t.Fatal("a refused start recorded an attempt")
	}
	fx.h.ok("mcp", "default", "--project", "app", "--clear")
	fx.h.ok("mcp", "default", "--clear")
	if out := fx.h.ok("attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1"); strings.Contains(out, "mcp:") {
		t.Fatalf("no default, receipt = %q", out)
	}
}

func TestMCPDefaultRefusesACodexSetItCannotMap(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	writeCodexSet(t, fx, "bad", `{"mcpServers":{"a":{"url":"http://127.0.0.1:9/mcp","cwd":"x"}}}`)
	fx.h.ok("mcp", "default", "bad")
	_, errOut, code := fx.h.run("attempt", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if want := `fleet: default set "bad" codex server a: type or key cwd is not supported; fix: hand mcp default --clear`; code != 2 || !strings.Contains(errOut, want) {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if len(fx.rt.creates) != 0 {
		t.Fatal("a pane was created")
	}
	if out := startCodex(fx, "--mcp", "none"); strings.Contains(out, "mcp:") {
		t.Fatalf("flag override: %q", out)
	}
}

func TestMCPDefaultMissingSetIsRefusedNamingSourceAndFix(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	writeSets(t, fx, "web", "gone")
	fx.h.ok("mcp", "default", "web")
	fx.h.ok("mcp", "default", "--project", "app", "gone")
	if err := os.Remove(filepath.Join(fx.h.home, "mcp", "gone.json")); err != nil {
		t.Fatal(err)
	}
	_, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	for _, want := range []string{`project app: default set "gone" has no mcp/gone.json`, "fix: hand mcp default --project app --clear"} {
		if code != 2 || !strings.Contains(errOut, want) {
			t.Fatalf("project: code=%d stderr=%q want %q", code, errOut, want)
		}
	}
	fx.h.ok("mcp", "default", "--project", "app", "--clear")
	if err := os.Remove(filepath.Join(fx.h.home, "mcp", "web.json")); err != nil {
		t.Fatal(err)
	}
	_, errOut, code = fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	for _, want := range []string{`fleet: default set "web" has no mcp/web.json`, "fix: hand mcp default --clear"} {
		if code != 2 || !strings.Contains(errOut, want) {
			t.Fatalf("fleet: code=%d stderr=%q want %q", code, errOut, want)
		}
	}
	if len(fx.rt.creates) != 0 {
		t.Fatal("a pane was created")
	}
	if _, errOut, code := fx.h.run("attempt", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--prompt-file", fx.brief, "t1"); code != 2 || !strings.Contains(errOut, `fleet: default set "web" has no mcp/web.json`) {
		t.Fatalf("codex: code=%d stderr=%q", code, errOut)
	}
	if out := startClaude(fx, "--mcp", "none"); strings.Contains(out, "default)") {
		t.Fatalf("flag override: %q", out)
	}
}
