package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPSecretReferencePlaces(t *testing.T) {
	const only = "only a value in env of a server may hold one"
	const whole = "as the whole value"
	server := func(s string) string { return `{"mcpServers":{"a":` + s + `}}` }
	for name, tc := range map[string]struct{ body, want string }{
		"env":              {server(`{"command":"s","env":{"TOKEN":"${secret:key}"}}`), ""},
		"args":             {server(`{"command":"s","args":["${secret:key}"]}`), only},
		"command":          {server(`{"command":"${secret:key}"}`), only},
		"url":              {server(`{"type":"http","url":"http://x.example/${secret:key}"}`), only},
		"headers":          {server(`{"type":"http","url":"http://x.example","headers":{"A":"${secret:key}"}}`), only},
		"env name":         {server(`{"command":"s","env":{"${secret:key}":"v"}}`), only},
		"hand":             {`{"mcpServers":{"a":{"command":"s"}},"hand":{"shared":{"a":{"args":["--port","{port}","${secret:key}"]}}}}`, only},
		"upper case":       {server(`{"command":"s","env":{"TOKEN":"${secret:KEY}"}}`), whole},
		"other case":       {server(`{"command":"s","env":{"TOKEN":"${Secret:key}"}}`), whole},
		"no braces":        {server(`{"command":"s","env":{"TOKEN":"$secret:key"}}`), whole},
		"no braces inside": {server(`{"command":"s","env":{"TOKEN":"Bearer $SECRET:key"}}`), ""},
		"no braces, args":  {server(`{"command":"s","args":["$secret:key","${SECRET:key}"]}`), ""},
		"no braces, raw":   {server(`{"command":"s","env":{"TOKEN":"$secret:key"}}`) + "x", ""},
		"shell text":       {server(`{"command":"sh","args":["-c","s \"${SECRET:?set it}\" ${SECRET:+-t} ${SECRET:=none} ${SECRET:0:4} -p $SECRET:8080 -u \"$secret:x\""]}`), ""},
		"shell, lower":     {server(`{"command":"sh","args":["-c","s ${secret:-a} ${secret:?b} ${secret:+c} ${secret:=d} ${secret:0:4}"]}`), ""},
		"dollar values":    {server(`{"command":"s","env":{"A":"pa$word","B":"u:$secret:x","C":"${SECRET:-x}","D":"$secrets"}}`), ""},
		"not closed":       {server(`{"command":"s","env":{"TOKEN":"${secret:key"}}`), whole},
		"part of value":    {server(`{"command":"s","env":{"TOKEN":"Bearer ${secret:key}"}}`), whole},
		"long name":        {server(`{"command":"s","env":{"TOKEN":"${secret:` + strings.Repeat("a", 65) + `}"}}`), whole},
		"other variable":   {server(`{"command":"s","args":["${HOME}"],"env":{"TOKEN":"${secret:key}"}}`), "takes no `${VAR}`"},
		"other key":        {server(`{"command":"s","cwd":"/x","env":{"TOKEN":"${secret:key}"}}`), "only type, command, args and env"},
		"not stdio":        {server(`{"type":"http","command":"s","env":{"TOKEN":"${secret:key}"}}`), "stdio server with a command"},
		"server name":      {`{"mcpServers":{"a b":{"command":"s","env":{"TOKEN":"${secret:key}"}}}}`, "its name is letters"},
		"not JSON":         {server(`{"command":"s","env":{"TOKEN":"${secret:key}"}}`) + "x", "not a JSON object"},
		"too large":        {server(`{"command":"s","args":["${secret:key}","` + strings.Repeat("a", 1<<20) + `"]}`), "larger than 1 MiB"},
		"no reference":     {`not JSON at all`, ""},
		"no secret server": {server(`{"command":"s","cwd":"/x","env":{"TOKEN":"${HOME}"}}`), ""},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "set.json")
			if err := os.WriteFile(file, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := ReadMCPFile(file)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}
