package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/toon"
)

func realPath(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func dropSession(t *testing.T, argv []string) []string {
	t.Helper()
	i := slices.Index(argv, "--session-id")
	if i < 0 || i+1 >= len(argv) {
		t.Fatalf("no session id in %q", argv)
	}
	return slices.Delete(slices.Clone(argv), i, i+2)
}

func TestMCPFlagStartsTheWorkerWithOnlyThatFile(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	file := filepath.Join(fx.h.home, "mcp.json")
	if err := os.WriteFile(file, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file = realPath(t, file)
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--mcp", "mcp.json", "--prompt-file", fx.brief, "t1")
	argv := dropSession(t, fx.rt.lastCreate().Command)
	if !slices.Equal(argv[1:8], []string{"--dangerously-skip-permissions", "--model", "sonnet", "--effort", "low", "--strict-mcp-config", "--mcp-config=" + file}) {
		t.Fatalf("argv = %q", argv)
	}
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "mcp: "+toon.Value(file)+"\n") {
		t.Fatalf("show = %q", show)
	}
}

func TestMCPFlagNamesASetInTheFleetHome(t *testing.T) {
	fx := newAttemptFixture(t)
	if err := os.Mkdir(filepath.Join(fx.h.home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	set := filepath.Join(fx.h.home, "mcp", "web.json")
	if err := os.WriteFile(set, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	set = realPath(t, set)
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--mcp", "web", "--prompt-file", fx.brief, "t1")
	argv := dropSession(t, fx.rt.lastCreate().Command)
	if !slices.Equal(argv[1:8], []string{"--dangerously-skip-permissions", "--model", "sonnet", "--effort", "low", "--strict-mcp-config", "--mcp-config=" + set}) {
		t.Fatalf("argv = %q", argv)
	}
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "mcp: "+toon.Value(set)+"\nmcp_set: web\n") {
		t.Fatalf("show = %q", show)
	}
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--mcp", "mcp/web.json", "--prompt-file", fx.brief, "t1")
	if show := fx.h.ok("attempt", "show", "a2"); !strings.Contains(show, "mcp_set: web\n") {
		t.Fatalf("path form show = %q", show)
	}
	if err := os.WriteFile(filepath.Join(fx.h.home, "mcp.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("attempt", "stop", "a2")
	fx.h.ok("attempt", "clean", "a2")
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--mcp", "mcp.json", "--prompt-file", fx.brief, "t1")
	if show := fx.h.ok("attempt", "show", "a3"); !strings.Contains(show, "mcp: ") || strings.Contains(show, "mcp_set") {
		t.Fatalf("plain path show = %q", show)
	}
}

func TestMCPNoneStartsTheWorkerWithNoMCPFile(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	if err := os.Mkdir(filepath.Join(fx.h.home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.h.home, "mcp", "none.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--mcp", "none", "--prompt-file", fx.brief, "t1")
	argv := dropSession(t, fx.rt.lastCreate().Command)
	if !slices.Equal(argv[1:7], []string{"--dangerously-skip-permissions", "--model", "sonnet", "--effort", "low", "--strict-mcp-config"}) {
		t.Fatalf("argv = %q", argv)
	}
	for _, arg := range argv {
		if strings.HasPrefix(arg, "--mcp-config") {
			t.Fatalf("argv = %q", argv)
		}
	}
	if show := fx.h.ok("attempt", "show", "a1"); strings.Contains(show, "mcp:") || strings.Contains(show, "mcp_set") {
		t.Fatalf("show = %q", show)
	}
}

func TestMCPFlagIsRefusedBeforeAnyWorkerRuns(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	if err := os.WriteFile(filepath.Join(fx.h.home, "mcp.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(fx.h.home, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "mcp.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "mcp.json"), filepath.Join(fx.h.home, "outside.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(fx.h.home, "outside")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Mkdir(filepath.Join(fx.h.home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "mcp.json"), filepath.Join(fx.h.home, "mcp", "evil.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fx.h.home, "mcp", "bad.json"), []byte(`{"mcpServers":{"a":{"url":"http://127.0.0.1:9/mcp","cwd":"x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fx.h.home, "scratch", "a1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.h.home, "scratch", "a1", "x.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	claude := []string{"--harness", "claude", "--model", "sonnet", "--effort", "low"}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"codex":         {[]string{"--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--mcp", "mcp.json"}, "--mcp mcp.json: mcp set has no mcpServers object"},
		"codex gone":    {[]string{"--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--mcp", "nope.json"}, "nope.json is not a file"},
		"codex set":     {[]string{"--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--mcp", "web"}, "no set mcp/web.json (a path like mcp.json is also accepted)"},
		"codex bad":     {[]string{"--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--mcp", "bad"}, "attempt start: --mcp bad: codex server a: type or key cwd is not supported"},
		"codex link":    {[]string{"--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--mcp", "evil"}, "outside the fleet home"},
		"opencode":      {[]string{"--harness", "opencode", "--mcp", "mcp.json"}, "--mcp is only available for claude and codex, not opencode: Hand knows no strict MCP mode for it"},
		"opencode none": {[]string{"--harness", "opencode", "--mcp", "none"}, "--mcp is only available for claude and codex, not opencode"},
		"agy":           {[]string{"--harness", "agy", "--model", "gemini-3.8-flash-low", "--mcp", "mcp.json"}, "--mcp is only available for claude and codex, not agy"},
		"copilot":       {[]string{"--harness", "copilot", "--model", "auto", "--mcp", "mcp.json"}, "--mcp is only available for claude and codex, not copilot"},
		"omp":           {[]string{"--harness", "omp", "--model", "m", "--mcp", "mcp.json"}, "--mcp is only available for claude and codex, not omp"},
		"missing set":   {append(slices.Clone(claude), "--mcp", "web"), "no set mcp/web.json (a path like mcp.json is also accepted)"},
		"set link":      {append(slices.Clone(claude), "--mcp", "evil"), "outside the fleet home"},
		"no harness":    {[]string{"--mcp", "mcp.json"}, "harness"},
		"bad harness":   {[]string{"--harness", "nope", "--mcp", "mcp.json"}, `harness "nope" must be one of`},
		"file link":     {append(slices.Clone(claude), "--mcp", "outside.json"), "outside the fleet home"},
		"dir link":      {append(slices.Clone(claude), "--mcp", "outside/mcp.json"), "outside the fleet home"},
		"scratch":       {append(slices.Clone(claude), "--mcp", "scratch/a1/x.json"), "scratch/"},
		"absolute":      {append(slices.Clone(claude), "--mcp", filepath.Join(fx.h.home, "mcp.json")), "must be a path inside the fleet home"},
		"parent":        {append(slices.Clone(claude), "--mcp", "../mcp.json"), "must be a path inside the fleet home"},
		"directory":     {append(slices.Clone(claude), "--mcp", "./dir"), "dir is not a file"},
		"missing":       {append(slices.Clone(claude), "--mcp", "nope.json"), "nope.json is not a file"},
	} {
		_, errOut, code := fx.h.run(append(append([]string{"attempt", "start"}, c.args...), "--prompt-file", fx.brief, "t1")...)
		if code != 2 || !strings.Contains(errOut, c.want) {
			t.Fatalf("%s: code=%d stderr=%q", name, code, errOut)
		}
		if len(fx.rt.creates) != 0 {
			t.Fatalf("%s: a pane was created", name)
		}
		if _, err := os.Stat(filepath.Dir(fx.h.worktree("t1-a1"))); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s: worktrees folder: %v", name, err)
		}
	}
}

func TestMCPFlagIsNotInheritedByContinueAndAbsentWithoutIt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	if err := os.WriteFile(filepath.Join(fx.h.home, "mcp.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--mcp", "mcp.json", "--prompt-file", fx.brief, "t1")
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "mcp: ") {
		t.Fatalf("show = %q", show)
	}
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	fx.h.ok("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	for _, arg := range dropSession(t, fx.rt.lastCreate().Command) {
		if strings.HasPrefix(arg, "--mcp-config") {
			t.Fatalf("a2 inherited %q", arg)
		}
	}
	if show := fx.h.ok("attempt", "show", "a2"); strings.Contains(show, "mcp:") {
		t.Fatalf("show = %q", show)
	}
}

func TestSupervisorStartHasNoMCPFlag(t *testing.T) {
	fx := newAttemptFixture(t)
	if _, errOut, code := fx.h.run("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--mcp", "mcp.json"); code != 2 || !strings.Contains(errOut, "flag provided but not defined: -mcp") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}
