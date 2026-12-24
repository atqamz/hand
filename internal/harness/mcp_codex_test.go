package harness

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func writeCodexSet(t *testing.T, body string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "web.json")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func codexPairs(pairs ...string) []string {
	var out []string
	for _, p := range pairs {
		out = append(out, "-c", "mcp_servers."+p)
	}
	return out
}

func TestCodexMCPMapsEachKey(t *testing.T) {
	rows := []struct {
		name string
		set  string
		want []string
	}{
		{"empty set", `{"mcpServers":{}}`, nil},
		{"url", `{"mcpServers":{"docs":{"url":"https://d.example/mcp?a=1&b=<2>"}}}`, codexPairs("docs.enabled=true", `docs.url="https://d.example/mcp?a=1&b=<2>"`)},
		{"url with http type", `{"mcpServers":{"docs":{"type":"http","url":"https://d.example/mcp"}}}`, codexPairs("docs.enabled=true", `docs.url="https://d.example/mcp"`)},
		{"command and args", `{"mcpServers":{"fs":{"command":"npx","args":["-y","pkg \"q\" \\ x"]}}}`, codexPairs("fs.enabled=true", `fs.command="npx"`, `fs.args=["-y","pkg \"q\" \\ x"]`)},
		{"command with stdio type and no args", `{"mcpServers":{"fs":{"type":"stdio","command":"npx","args":[]}}}`, codexPairs("fs.enabled=true", `fs.command="npx"`)},
		{"command with an empty args list", `{"mcpServers":{"fs":{"command":"npx","args":[]}}}`, codexPairs("fs.enabled=true", `fs.command="npx"`)},
		{"header wholly a variable", `{"mcpServers":{"d":{"url":"https://d.example","headers":{"X-Key":"${DOCS_KEY}","X-Other":"$OTHER"}}}}`, codexPairs("d.enabled=true", `d.url="https://d.example"`, `d.env_http_headers={"X-Key"="DOCS_KEY","X-Other"="OTHER"}`)},
		{"bearer", `{"mcpServers":{"d":{"url":"https://d.example","headers":{"authorization":"Bearer ${TOK}"}}}}`, codexPairs("d.enabled=true", `d.url="https://d.example"`, `d.bearer_token_env_var="TOK"`)},
		{"literal header", `{"mcpServers":{"d":{"url":"https://d.example","headers":{"X-Mode":"fast","X-Key":"${K}"}}}}`, codexPairs("d.enabled=true", `d.url="https://d.example"`, `d.env_http_headers={"X-Key"="K"}`, `d.http_headers={"X-Mode"="fast"}`)},
		{"env forwarded and literal", `{"mcpServers":{"fs":{"command":"c","env":{"TOKEN":"${TOKEN}","B":"$B","MODE":"fast"}}}}`, codexPairs("fs.enabled=true", `fs.command="c"`, `fs.env_vars=["B","TOKEN"]`, `fs.env={MODE="fast"}`)},
		{"two servers in name order", `{"mcpServers":{"b":{"command":"x"},"a":{"url":"https://a.example"}}}`, codexPairs("a.enabled=true", `a.url="https://a.example"`, "b.enabled=true", `b.command="x"`)},
		{"a dollar that is no variable", `{"mcpServers":{"a":{"command":"echo","args":["$5","a$"]}}}`, codexPairs("a.enabled=true", `a.command="echo"`, `a.args=["$5","a$"]`)},
		{"name with an underscore and a dash", `{"mcpServers":{"a_b-1":{"command":"x"}}}`, codexPairs("a_b-1.enabled=true", `a_b-1.command="x"`)},
	}
	for _, row := range rows {
		got, err := codexMCP(writeCodexSet(t, row.set))
		if err != nil || !slices.Equal(got, row.want) {
			t.Errorf("%s: got %q, %v; want %q", row.name, got, err, row.want)
		}
	}
}

func TestCodexMCPRefusesWithOneOfSixReasons(t *testing.T) {
	const secret = "ghp_" + "qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq"
	const name = `its name must be letters, digits, "_" or "-"`
	const unsupported = "type or key "
	const literal = "looks like a literal secret at web."
	const header = `must be wholly ${VAR} or Authorization: Bearer ${VAR}`
	const variable = "a value holds a variable or a control character"
	rows := []struct {
		name string
		set  string
		want string
	}{
		{"dotted name", `{"mcpServers":{"a.b":{"command":"x"}}}`, "codex server a.b: " + name},
		{"spaced name", `{"mcpServers":{"a b":{"command":"x"}}}`, "codex server a b: " + name},
		{"long name", `{"mcpServers":{"` + strings.Repeat("a", 65) + `":{"command":"x"}}}`, "codex server #1: " + name},
		{"secret as a name", `{"mcpServers":{"` + secret + `":{"command":"x"}}}`, "codex server #1: " + name},
		{"sse type", `{"mcpServers":{"a":{"type":"sse","url":"https://a.example"}}}`, "codex server a: " + unsupported + "type is not supported"},
		{"stdio type on a url", `{"mcpServers":{"a":{"type":"stdio","url":"https://a.example"}}}`, "codex server a: " + unsupported + "type is not supported"},
		{"other key", `{"mcpServers":{"a":{"command":"x","cwd":"/"}}}`, "codex server a: " + unsupported + "cwd is not supported"},
		{"url and command", `{"mcpServers":{"a":{"command":"x","url":"https://a.example"}}}`, "codex server a: " + unsupported + "command is not supported"},
		{"neither url nor command", `{"mcpServers":{"a":{"args":["x"]}}}`, "codex server a: " + unsupported + "type is not supported"},
		{"server not an object", `{"mcpServers":{"a":"x"}}`, "codex server a: " + unsupported + "type is not supported"},
		{"args on a url", `{"mcpServers":{"a":{"url":"https://a.example","args":[]}}}`, "codex server a: " + unsupported + "args is not supported"},
		{"env on a url", `{"mcpServers":{"a":{"url":"https://a.example","env":{}}}}`, "codex server a: " + unsupported + "env is not supported"},
		{"headers on a command", `{"mcpServers":{"a":{"command":"x","headers":{}}}}`, "codex server a: " + unsupported + "headers is not supported"},
		{"args not strings", `{"mcpServers":{"a":{"command":"x","args":[1]}}}`, "codex server a: " + unsupported + "args is not supported"},
		{"url not a string", `{"mcpServers":{"a":{"url":1}}}`, "codex server a: " + unsupported + "url is not supported"},
		{"secret in url", `{"mcpServers":{"a":{"url":"https://a.example/?t=` + secret + `"}}}`, "codex server a: " + literal + "a.url; use ${VAR}"},
		{"secret in command", `{"mcpServers":{"a":{"command":"` + secret + `"}}}`, "codex server a: " + literal + "a.command; a command cannot hold a variable, put the secret in an env value"},
		{"secret in an env value named command", `{"mcpServers":{"a":{"command":"x","env":{"command":"` + secret + `"}}}}`, "codex server a: " + literal + "a.env.command; use ${VAR}"},
		{"secret in args", `{"mcpServers":{"a":{"command":"x","args":["` + secret + `"]}}}`, "codex server a: " + literal + "a.args; use ${VAR}"},
		{"secret in env", `{"mcpServers":{"a":{"command":"x","env":{"K":"` + secret + `"}}}}`, "codex server a: " + literal + "a.env.K; use ${VAR}"},
		{"secret in header", `{"mcpServers":{"a":{"url":"https://a.example","headers":{"X-K":"` + secret + `"}}}}`, "codex server a: " + literal + "a.headers.X-K; use ${VAR}"},
		{"secret as an env name", `{"mcpServers":{"a":{"command":"x","env":{"` + secret + `":"1"}}}}`, "codex server a: " + literal + "a.env.key #1; use ${VAR}"},
		{"secret as a header name", `{"mcpServers":{"a":{"url":"https://a.example","headers":{"` + secret + `":"1"}}}}`, "codex server a: " + literal + "a.headers.key #1; use ${VAR}"},
		{"literal bearer", `{"mcpServers":{"a":{"url":"https://a.example","headers":{"Authorization":"Bearer abcdefghijkl"}}}}`, "codex server a: " + literal + "a.headers.Authorization; use ${VAR}"},
		{"variable inside a header", `{"mcpServers":{"a":{"url":"https://a.example","headers":{"X-K":"k-${V}"}}}}`, "codex server a: header X-K " + header},
		{"header default", `{"mcpServers":{"a":{"url":"https://a.example","headers":{"X-K":"${V:-d}"}}}}`, "codex server a: header X-K " + header},
		{"two bearers", `{"mcpServers":{"a":{"url":"https://a.example","headers":{"Authorization":"Bearer ${A}","authorization":"Bearer ${B}"}}}}`, "codex server a: header authorization " + header},
		{"env under another name", `{"mcpServers":{"a":{"command":"x","env":{"K":"${V}"}}}}`, "codex server a: env K must be ${K}: codex forwards a variable by its own name"},
		{"variable inside env", `{"mcpServers":{"a":{"command":"x","env":{"K":"a${K}"}}}}`, "codex server a: " + variable},
		{"env default", `{"mcpServers":{"a":{"command":"x","env":{"K":"${K:-d}"}}}}`, "codex server a: " + variable},
		{"variable in url", `{"mcpServers":{"a":{"url":"https://${HOST}/mcp"}}}`, "codex server a: " + variable},
		{"variable in args", `{"mcpServers":{"a":{"command":"x","args":["$HOME"]}}}`, "codex server a: " + variable},
		{"newline in args", `{"mcpServers":{"a":{"command":"x","args":["a\nb"]}}}`, "codex server a: " + variable},
		{"tab in command", `{"mcpServers":{"a":{"command":"x\ty"}}}`, "codex server a: " + variable},
		{"NUL in url", `{"mcpServers":{"a":{"url":"https://a.example/\u0000"}}}`, "codex server a: " + variable},
		{"DEL in url", "{\"mcpServers\":{\"a\":{\"url\":\"https://a.example/\x7f\"}}}", "codex server a: " + variable},
		{"DEL in env value", "{\"mcpServers\":{\"a\":{\"command\":\"x\",\"env\":{\"K\":\"a\x7f\"}}}}", "codex server a: " + variable},
		{"control in a header name", `{"mcpServers":{"a":{"url":"https://a.example","headers":{"X\u0001":"v"}}}}`, "codex server a: " + variable},
		{"empty url", `{"mcpServers":{"a":{"url":""}}}`, "codex server a: " + unsupported + "url is not supported"},
		{"empty command", `{"mcpServers":{"a":{"command":""}}}`, "codex server a: " + unsupported + "command is not supported"},
		{"unsafe unknown key", `{"mcpServers":{"a":{"command":"x","$x":1}}}`, "codex server a: " + unsupported + "key #1 is not supported"},
		{"secret as an unknown key", `{"mcpServers":{"a":{"command":"x","` + secret + `":1}}}`, "codex server a: " + unsupported + "key #2 is not supported"},
		{"bearer with a bare variable", `{"mcpServers":{"a":{"url":"https://a.example","headers":{"Authorization":"Bearer $V"}}}}`, "codex server a: " + literal + "a.headers.Authorization; use ${VAR}"},
		{"not JSON", `{"mcpServers":{"a":`, "mcp set is not valid JSON"},
		{"no mcpServers", `{"servers":{}}`, "mcp set has no mcpServers object"},
		{"mcpServers an array", `{"mcpServers":[]}`, "mcp set has no mcpServers object"},
		{"over 1 MiB", `{"mcpServers":{},"pad":"` + strings.Repeat("x", 1<<20) + `"}`, "mcp set is larger than 1 MiB"},
	}
	for _, row := range rows {
		file := writeCodexSet(t, row.set)
		for what, err := range map[string]error{"codexMCP": codexMCPErr(file), "CheckMCPSet": CheckMCPSet("codex", file)} {
			if !errors.Is(err, state.ErrInvalid) || strings.TrimPrefix(err.Error(), state.ErrInvalid.Error()+": ") != row.want || strings.Contains(err.Error(), secret) {
				t.Errorf("%s %s: err = %v; want %q", row.name, what, err, row.want)
			}
		}
		if _, err := Argv("/bin/codex", Spec{"codex", "gpt-6-luna", ""}, "go", "/w", file); !errors.Is(err, state.ErrInvalid) {
			t.Errorf("%s: Argv err = %v", row.name, err)
		}
	}
}

func codexMCPErr(file string) error {
	_, err := codexMCP(file)
	return err
}

func TestCodexMCPReadsTheGeneratedFileForASharedServer(t *testing.T) {
	source := `{"mcpServers":{"shared":{"command":"npx","args":["srv"],"env":{"K":"${OTHER}"}},"docs":{"url":"https://d.example"}},"hand":{"shared":{"shared":{}}}}`
	file := writeCodexSet(t, source)
	if err := CheckMCPSet("codex", file); err != nil {
		t.Fatalf("CheckMCPSet skips a shared server: %v", err)
	}
	f, err := ReadMCPFile(file)
	if err != nil {
		t.Fatal(err)
	}
	content, err := MCPGenerate(f, map[string]string{"shared": "http://127.0.0.1:4100/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := codexMCP(writeCodexSet(t, string(content)))
	want := codexPairs("docs.enabled=true", `docs.url="https://d.example"`, "shared.enabled=true", `shared.url="http://127.0.0.1:4100/mcp"`)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("generated = %q, %v; want %q", got, err, want)
	}
	secret := "ghp_" + strings.Repeat("q", 36)
	for _, row := range []struct{ name, set string }{
		{"variable in the path", `{"mcpServers":{"svc":{"command":"npx"}},"hand":{"shared":{"svc":{"path":"/$x"}}}}`},
		{"braced variable in the path", `{"mcpServers":{"svc":{"command":"npx"}},"hand":{"shared":{"svc":{"path":"/${x}"}}}}`},
		{"tab in the path", `{"mcpServers":{"svc":{"command":"npx"}},"hand":{"shared":{"svc":{"path":"/\t"}}}}`},
		{"DEL in the path", `{"mcpServers":{"svc":{"command":"npx"}},"hand":{"shared":{"svc":{"path":"/\u007f"}}}}`},
		{"secret in the path", `{"mcpServers":{"svc":{"command":"npx"}},"hand":{"shared":{"svc":{"path":"/` + secret + `"}}}}`},
		{"secret as the name", `{"mcpServers":{"sk-` + strings.Repeat("a", 30) + `":{"command":"npx"}},"hand":{"shared":{"sk-` + strings.Repeat("a", 30) + `":{}}}}`},
	} {
		file := writeCodexSet(t, row.set)
		checkErr := CheckMCPSet("codex", file)
		src, err := ReadMCPFile(file)
		if err != nil {
			t.Fatalf("%s: %v", row.name, err)
		}
		if len(src.Services) != 1 {
			t.Fatalf("%s: services = %v", row.name, src.Services)
		}
		content, err := MCPGenerate(src, map[string]string{src.Services[0].Name: "http://127.0.0.1:4100" + src.Services[0].Path}, nil)
		if err != nil {
			t.Fatalf("%s: %v", row.name, err)
		}
		_, buildErr := codexMCP(writeCodexSet(t, string(content)))
		if checkErr == nil || buildErr == nil || checkErr.Error() != buildErr.Error() || strings.Contains(checkErr.Error(), secret) {
			t.Errorf("%s: CheckMCPSet = %v, builder = %v", row.name, checkErr, buildErr)
		}
	}
	other := writeCodexSet(t, strings.Replace(source, `"docs":{"url":"https://d.example"}`, `"docs":{"url":"https://d.example","cwd":"/"}`, 1))
	if err := CheckMCPSet("codex", other); err == nil || !strings.Contains(err.Error(), "codex server docs: type or key cwd") {
		t.Fatalf("CheckMCPSet with a bad non-shared server = %v", err)
	}
	if err := CheckMCPSet("codex", writeCodexSet(t, `{"mcpServers":{"a":{"command":"x"}},"hand":{"shared":{"b":{}}}}`)); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "hand: shared.b") {
		t.Fatalf("CheckMCPSet with a bad hand key = %v", err)
	}
}

func TestMCPModeAndCheckMCPSetFollowTheHarness(t *testing.T) {
	for h, want := range map[string]string{"claude": MCPModeFile, "codex": MCPModeOverrides, "opencode": MCPModeNone, "agy": MCPModeNone, "copilot": MCPModeNone, "omp": MCPModeNone, "nope": MCPModeNone} {
		if got := MCPMode(h); got != want {
			t.Errorf("MCPMode(%s) = %s, want %s", h, got, want)
		}
	}
	bad := writeCodexSet(t, `{"mcpServers":{"a b":{"command":"x"}}}`)
	if err := CheckMCPSet("claude", bad); err != nil {
		t.Fatalf("claude takes any set: %v", err)
	}
	for _, h := range []string{"opencode", "agy", "copilot", "omp"} {
		if err := CheckMCPSet(h, bad); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "mcp is only available for claude and codex, not "+h+": Hand knows no strict MCP mode for it") {
			t.Errorf("CheckMCPSet(%s) = %v", h, err)
		}
	}
	if err := CheckMCPSet("codex", ""); err != nil {
		t.Fatalf("CheckMCPSet(codex, empty) = %v", err)
	}
	if err := CheckMCP("codex", "x.json"); err != nil {
		t.Fatalf("CheckMCP(codex) = %v", err)
	}
}
