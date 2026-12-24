package harness

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

const sharedSet = `{"mcpServers":{"browser":{"command":"npx","args":["-y","pw"],"env":{"K":"v"}},"docs":{"type":"http","url":"https://d.example/mcp"}},"hand":{"shared":{"browser":{"args":["--host","{host}","--port","{port}"],"path":"/x","port":4100,"idle":"0"}}}}`

func TestMCPSharedParsesDeclaredServices(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, "set.json")
	if err := os.WriteFile(file, []byte(sharedSet), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := ReadMCPFile(file)
	if err != nil || !f.Hand || len(f.Services) != 1 {
		t.Fatalf("file = %+v, %v", f, err)
	}
	svc := f.Services[0]
	exe, args := svc.Argv(4100)
	if svc.Port != 4100 || svc.Idle != 0 || svc.Path != "/x" || exe != "npx" || !slices.Equal(args, []string{"-y", "pw", "--host", "127.0.0.1", "--port", "4100"}) || !slices.Equal(svc.Env, []string{"K=v"}) {
		t.Fatalf("service = %+v, argv %q %q", svc, exe, args)
	}
	if svc.URL(4100) != "http://127.0.0.1:4100/x" {
		t.Fatalf("url = %q", svc.URL(4100))
	}
	other := svc
	other.Port = 4101
	if svc.Hash() == other.Hash() || svc.Hash() != svc.Hash() {
		t.Fatal("hash must follow the definition")
	}
}

func TestMCPSharedDefaultsAndBridge(t *testing.T) {
	doc := `{"mcpServers":{"b":{"command":"my srv","args":["it's"]}},"hand":{"shared":{"b":{"bridge":["gw","--stdio","{cmd}","--port","{port}","--host","{host}"]}}}}`
	var m map[string]any
	if err := json.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatal(err)
	}
	services, err := mcpServices(m)
	if err != nil || len(services) != 1 {
		t.Fatalf("services = %+v, %v", services, err)
	}
	svc := services[0]
	if svc.Port != 0 || svc.Idle != MCPServiceIdle || svc.Path != MCPServicePath {
		t.Fatalf("defaults = %+v", svc)
	}
	exe, args := svc.Argv(7)
	want := []string{"--stdio", `'my srv' 'it'\''s'`, "--port", "7", "--host", "127.0.0.1"}
	if exe != "gw" || !slices.Equal(args, want) {
		t.Fatalf("argv = %q %q", exe, args)
	}
}

func TestMCPSharedRefusesWhatItCannotRun(t *testing.T) {
	servers := `"mcpServers":{"b":{"command":"x"},"web":{"type":"http","url":"https://u"},"sk-aaaaaaaaaaaaaaaaaaaaaaaaaaaa":{"command":"x"},"Up":{"command":"x"}}`
	cases := []struct{ name, hand, want string }{
		{"not an object", `[]`, "not an object"},
		{"unknown key", `{"x":{}}`, "unknown field x"},
		{"shared not an object", `{"shared":[]}`, "shared is not an object"},
		{"no such server", `{"shared":{"nope":{}}}`, "no stdio server"},
		{"http server", `{"shared":{"web":{}}}`, "no stdio server"},
		{"bad name", `{"shared":{"Up":{}}}`, "1-64 of a-z"},
		{"spec not an object", `{"shared":{"b":1}}`, "shared.b is not an object"},
		{"unknown field", `{"shared":{"b":{"env":{}}}}`, "unknown field env"},
		{"bridge and args", `{"shared":{"b":{"bridge":["a"],"args":["b"]}}}`, "exclusive"},
		{"empty bridge", `{"shared":{"b":{"bridge":[]}}}`, "bridge is empty"},
		{"args not strings", `{"shared":{"b":{"args":[1]}}}`, "args must be a list of strings"},
		{"path", `{"shared":{"b":{"path":"mcp"}}}`, "path must start with /"},
		{"port word", `{"shared":{"b":{"port":"x"}}}`, "port must be"},
		{"port low", `{"shared":{"b":{"port":0}}}`, "port must be 1 to 65535"},
		{"port fraction", `{"shared":{"b":{"port":1.5}}}`, "port must be 1 to 65535"},
		{"port null", `{"shared":{"b":{"port":null}}}`, "port must be"},
		{"idle", `{"shared":{"b":{"idle":"soon"}}}`, "idle must be a duration"},
		{"idle negative", `{"shared":{"b":{"idle":"-1m"}}}`, "idle must be a duration"},
		{"idle number", `{"shared":{"b":{"idle":5}}}`, "idle must be a duration"},
	}
	for _, c := range cases {
		var m map[string]any
		if err := json.Unmarshal([]byte(`{`+servers+`,"hand":`+c.hand+`}`), &m); err != nil {
			t.Fatal(err)
		}
		_, err := mcpServices(m)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}

func TestMCPSharedErrorsNeverNameATokenShapedServer(t *testing.T) {
	tok := "sk-aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var m map[string]any
	if err := json.Unmarshal([]byte(`{"mcpServers":{"`+tok+`":{"command":"x"}},"hand":{"shared":{"`+tok+`":{"idle":"soon"}}}}`), &m); err != nil {
		t.Fatal(err)
	}
	_, err := mcpServices(m)
	if err == nil || strings.Contains(err.Error(), tok) {
		t.Fatalf("err = %v", err)
	}
}

func TestMCPSharedSetListsItsSharedServersAndAnInvalidOneIsInvalid(t *testing.T) {
	home := t.TempDir()
	writeSetFile(t, home, "web", sharedSet, 0o600)
	writeSetFile(t, home, "bad", `{"mcpServers":{},"hand":{"shared":{"ghost":{}}}}`, 0o600)
	sets, err := ReadMCPSets(home)
	if err != nil || len(sets) != 2 {
		t.Fatalf("sets = %+v, %v", sets, err)
	}
	if bad := sets[0]; bad.Error == "" || !strings.Contains(bad.Error, "no stdio server") || len(bad.Shared) != 0 {
		t.Fatalf("bad = %+v", bad)
	}
	if web := sets[1]; web.Error != "" || !slices.Equal(web.Shared, []string{"browser"}) || !slices.Equal(web.Servers, []string{"browser", "docs"}) {
		t.Fatalf("web = %+v", web)
	}
}

func TestMCPGenerateKeepsOtherServersAndDropsEnvAndHand(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, "set.json")
	if err := os.WriteFile(file, []byte(sharedSet), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := ReadMCPFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out, err := MCPGenerate(f, map[string]string{"browser": "http://127.0.0.1:4100/x"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Servers map[string]map[string]any `json:"mcpServers"`
		Hand    any                       `json:"hand"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	browser := doc.Servers["browser"]
	if doc.Hand != nil || len(browser) != 2 || browser["type"] != "http" || browser["url"] != "http://127.0.0.1:4100/x" || doc.Servers["docs"]["url"] != "https://d.example/mcp" {
		t.Fatalf("generated = %s", out)
	}
	for _, leak := range []string{`"env"`, `"hand"`, `"npx"`, `"K"`} {
		if strings.Contains(string(out), leak) {
			t.Fatalf("generated config holds %s: %s", leak, out)
		}
	}
	again, _ := MCPGenerate(f, map[string]string{"browser": "http://127.0.0.1:4100/x"}, nil)
	if string(again) != string(out) || MCPGeneratedFile(out) != MCPGeneratedFile(again) {
		t.Fatal("generation must be deterministic")
	}
	if !MCPUsesPort(out, 4100) || MCPUsesPort(out, 4101) || MCPUsesPort([]byte("nope"), 4100) {
		t.Fatal("MCPUsesPort")
	}
	if !MCPUsesPort([]byte(`{"mcpServers":{"b":{"type":"http","url":"http://127.0.0.1:4100/other"}}}`), 4100) || MCPUsesPort([]byte(`{"mcpServers":{"b":{"type":"http","url":"http://127.0.0.1:41000/x"}}}`), 4100) {
		t.Fatal("MCPUsesPort must follow the port and not the path")
	}
}

func TestMCPReadFilePassesASetWithoutAHandKeyThroughAtAnySize(t *testing.T) {
	read := func(body string) (MCPFile, error) {
		file := filepath.Join(t.TempDir(), "set.json")
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return ReadMCPFile(file)
	}
	for name, body := range map[string]string{
		"out of range": `{"mcpServers":{},"port":1e400}`,
		"too large":    `{"mcpServers":{},"pad":"` + strings.Repeat("x", mcpSetLimit) + `"}`,
		"not json":     `not json`,
	} {
		if f, err := read(body); err != nil || f.Hand || len(f.Services) != 0 {
			t.Fatalf("%s: file = %+v, %v", name, f, err)
		}
	}
	for name, body := range map[string]string{
		"out of range": `{"mcpServers":{},"port":1e400,"hand":{}}`,
		"too large":    `{"mcpServers":{},"pad":"` + strings.Repeat("x", mcpSetLimit) + `","hand":{}}`,
	} {
		if _, err := read(body); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("%s: err = %v, want invalid", name, err)
		}
	}
}
