package cli_test

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func writeCodexSet(t *testing.T, fx *attemptFixture, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(fx.h.home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.h.home, "mcp", name+".json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func startCodex(fx *attemptFixture, extra ...string) string {
	args := append([]string{"attempt", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low"}, extra...)
	return fx.h.ok(append(args, "--prompt-file", fx.brief, "t1")...)
}

func wrapperFlags(t *testing.T, fx *attemptFixture) []string {
	t.Helper()
	cmd := fx.rt.lastSent().Command
	i := slices.Index(cmd, "--")
	if len(cmd) < 5 || cmd[1] != "attempt" || cmd[2] != "_exec" || i < 0 {
		t.Fatalf("pane command = %q", cmd)
	}
	return cmd[3:i]
}

const codexSetBody = `{"mcpServers":{"tools":{"command":"mytool","args":["--x"]},"docs":{"url":"http://127.0.0.1:9/mcp"}}}`

func TestMCPFlagStartsCodexWithTheSetsServers(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	writeCodexSet(t, fx, "web", codexSetBody)
	out := startCodex(fx, "--mcp", "web")
	if strings.Contains(out, "default)") {
		t.Fatalf("flag receipt names a default: %q", out)
	}
	if flags := wrapperFlags(t, fx); !slices.Contains(flags, "--codex-mcp") || flags[slices.Index(flags, "--codex-repo")+1] != fx.repo {
		t.Fatalf("wrapper = %q, want --codex-repo %s", fx.rt.lastSent().Command, fx.repo)
	}
	argv := fx.rt.lastCreate().Command
	wt := fx.h.worktree("t1-a1")
	want := []string{
		"--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", wt, "-m", "gpt-6-luna",
		"-c", "model_reasoning_effort=low",
		"-c", "mcp_servers.docs.enabled=true", "-c", `mcp_servers.docs.url="http://127.0.0.1:9/mcp"`,
		"-c", "mcp_servers.tools.enabled=true", "-c", `mcp_servers.tools.command="mytool"`, "-c", `mcp_servers.tools.args=["--x"]`,
	}
	if !slices.Equal(argv[1:len(argv)-1], want) || !strings.HasPrefix(argv[len(argv)-1], "Fix the login bug") {
		t.Fatalf("argv = %q", argv)
	}
	show := fx.h.ok("attempt", "show", "a1")
	if !strings.Contains(show, "mcp: "+toon.Value("codex overrides (servers docs, tools)")+"\n") || strings.Contains(show, "mcp_set") {
		t.Fatalf("show = %q", show)
	}
	stopClean(fx, "a1")

	out = startCodex(fx, "--mcp", "none")
	if strings.Contains(out, "mcp:") || !slices.Contains(wrapperFlags(t, fx), "--codex-mcp") {
		t.Fatalf("none: out=%q wrapper=%q", out, fx.rt.lastSent().Command)
	}
	for _, arg := range fx.rt.lastCreate().Command {
		if strings.Contains(arg, "mcp_servers") {
			t.Fatalf("none argv = %q", fx.rt.lastCreate().Command)
		}
	}
	if show := fx.h.ok("attempt", "show", "a2"); strings.Contains(show, "mcp:") {
		t.Fatalf("none show = %q", show)
	}
	stopClean(fx, "a2")

	startCodex(fx)
	if !slices.Contains(wrapperFlags(t, fx), "--codex-mcp") {
		t.Fatalf("no flag, no default: wrapper = %q", fx.rt.lastSent().Command)
	}
	stopClean(fx, "a3")

	fx.start()
	if slices.Contains(wrapperFlags(t, fx), "--codex-mcp") {
		t.Fatalf("claude wrapper = %q", fx.rt.lastSent().Command)
	}
}

func TestCodexMCPKeepsValuesOutOfEveryRecord(t *testing.T) {
	t.Parallel()
	const sentinel = "SENTINEL-4f9c1e"
	fx := newAttemptFixture(t)
	fx.h.vars["HAND_T_TOKEN"] = sentinel
	writeCodexSet(t, fx, "web", `{"mcpServers":{"docs":{"url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer ${HAND_T_TOKEN}","X-Key":"${HAND_T_TOKEN}"}},"tools":{"command":"mytool","env":{"HAND_T_TOKEN":"${HAND_T_TOKEN}","MODE":"plain"}}}}`)
	writeCodexSet(t, fx, "leak", `{"mcpServers":{"docs":{"url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer `+sentinel+`"}}}}`)
	writeCodexSet(t, fx, "leakenv", `{"mcpServers":{"tools":{"command":"mytool","env":{"API_KEY":"`+sentinel+`"}}}}`)
	writeCodexSet(t, fx, "leakvars", `{"mcpServers":{"tools":{"command":"mytool","env_vars":["`+sentinel+`"]}}}`)

	for _, c := range []struct{ set, want string }{{"leak", "looks like a literal secret"}, {"leakenv", "looks like a literal secret"}, {"leakvars", "type or key env_vars is not supported"}} {
		_, errOut, code := fx.h.run("attempt", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--mcp", c.set, "--prompt-file", fx.brief, "t1")
		if code != 2 || !strings.Contains(errOut, c.want) || strings.Contains(errOut, sentinel) {
			t.Fatalf("%s: code=%d stderr=%q", c.set, code, errOut)
		}
		if len(fx.rt.creates) != 0 {
			t.Fatalf("%s: a pane was created", c.set)
		}
	}

	startCodex(fx, "--mcp", "web")
	got := []string{strings.Join(fx.rt.lastSent().Command, "\x00"), fx.h.ok("attempt", "show", "a1")}
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	const token = "[redacted:assignment]"
	req := httptest.NewRequest("GET", "/api/v1/attempt/a1", nil)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	board.New(st, token, board.Options{Controls: true}).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("board detail: status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"a1"`) {
		t.Fatalf("board detail is not attempt a1: %q", rec.Body.String())
	}
	got = append(got, rec.Body.String())
	files, err := filepath.Glob(filepath.Join(fx.h.home, "hand.db*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("db files = %q, %v", files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		got = append(got, string(b))
	}
	for i, s := range got {
		if strings.Contains(s, sentinel) {
			t.Errorf("record %d holds the secret value", i)
		}
	}
	if !strings.Contains(got[0], `mcp_servers.docs.bearer_token_env_var="HAND_T_TOKEN"`) || !strings.Contains(got[0], `mcp_servers.docs.env_http_headers={"X-Key"="HAND_T_TOKEN"}`) {
		t.Fatalf("pane command lacks the variable names: %q", got[0])
	}
	if !strings.Contains(got[0], `mcp_servers.tools.env_vars=["HAND_T_TOKEN"]`) || !strings.Contains(got[0], `mcp_servers.tools.env={MODE="plain"}`) {
		t.Fatalf("pane command lacks the env entries: %q", got[0])
	}
	if regexp.MustCompile(`(?i)bearer\s+[a-z0-9]`).MatchString(got[0]) {
		t.Fatalf("pane command = %q", got[0])
	}
}

func TestCodexMCPSetIsCheckedBeforeAnyServiceStarts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hand.shared is refused on Windows")
	}
	fx := newAttemptFixture(t)
	writeCodexSet(t, fx, "shared", `{"mcpServers":{"browser":{"command":"npx","args":["-y","pw"]},"bad":{"command":"x","cwd":"y"}},"hand":{"shared":{"browser":{"args":["--port","{port}"],"idle":"0"}}}}`)
	fx.h.ok("mcp", "default", "shared")
	for _, extra := range [][]string{nil, {"--mcp", "shared"}} {
		args := append([]string{"attempt", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low"}, extra...)
		start := time.Now()
		_, errOut, code := fx.h.run(append(args, "--prompt-file", fx.brief, "t1")...)
		if code != 2 || !strings.Contains(errOut, "type or key cwd is not supported") || time.Since(start) > 20*time.Second {
			t.Fatalf("%q: code=%d after %s stderr=%q", extra, code, time.Since(start), errOut)
		}
		if _, err := os.Stat(filepath.Join(fx.h.home, "mcp-run")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%q: mcp-run: %v", extra, err)
		}
		if len(fx.rt.creates) != 0 {
			t.Fatalf("%q: a pane was created", extra)
		}
	}
}
