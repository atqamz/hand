package harness

import (
	"reflect"
	"testing"
)

func TestArgvMCP(t *testing.T) {
	got := ArgvMCP([]string{"claude", "--strict-mcp-config", "--mcp-config=/a/b.json", "--mcp-config=x"})
	if got.File != "/a/b.json" || got.Servers != nil || got.URLs != nil {
		t.Fatalf("claude: %+v", got)
	}
	got = ArgvMCP([]string{"codex", "-c", `mcp_servers.a.url="http://127.0.0.1:4100/mcp"`, "-c", "mcp_servers.a.enabled=true", "-c", `mcp_servers."b.c".command="x"`, "-c", "model=1", "-c", "mcp_servers.z.url=\"http://h/\""})
	if got.File != "" || !reflect.DeepEqual(got.Servers, []string{"a", "b.c"}) || !reflect.DeepEqual(got.URLs, []string{"http://127.0.0.1:4100/mcp"}) {
		t.Fatalf("codex: %+v", got)
	}
	if !reflect.DeepEqual(got.Keys, map[string][]string{"a": {"url", "enabled"}, "b.c": {"command"}}) {
		t.Fatalf("keys: %+v", got.Keys)
	}
	if g := ArgvMCP([]string{"codex", "-c", "mcp_servers.p.url=\"http://127.0.0.1:1/\""}); g.Servers != nil {
		t.Fatalf("prompt read: %+v", g)
	}
	if g := ArgvMCP([]string{"codex", "-c", `mcp_servers."".k=1`, "prompt"}); g.Servers != nil || g.Keys != nil {
		t.Fatalf("empty quoted name: %+v", g)
	}
	if g := ArgvMCP(nil); g.File != "" {
		t.Fatal("nil")
	}
}

func TestMCPURLUsesPort(t *testing.T) {
	for u, want := range map[string]bool{
		"http://127.0.0.1:80":     true,
		"http://127.0.0.1:80/x":   true,
		"http://127.0.0.1:8080":   false,
		"http://127.0.0.1:80@h/":  false,
		"https://127.0.0.1:80/":   false,
		"http://127.0.0.1:80?q=1": false,
	} {
		if MCPURLUsesPort(u, 80) != want {
			t.Errorf("%s", u)
		}
	}
}
