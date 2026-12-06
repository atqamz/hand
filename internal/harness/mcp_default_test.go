package harness

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestResolveMCPTakesTheFirstNamedLevel(t *testing.T) {
	for _, c := range []struct {
		name                      string
		flag, typ, project, fleet string
		set, source               string
	}{
		{"all five", "f", "t", "p", "d", "f", "flag"},
		{"flag none beats the rest", MCPNone, "t", "p", "d", "none", "flag"},
		{"type", "", "t", "p", "d", "t", "type"},
		{"project", "", "", "p", "d", "p", "project"},
		{"project none beats the fleet", "", "", MCPNone, "d", "none", "project"},
		{"fleet", "", "", "", "d", "d", "fleet"},
		{"fleet none", "", "", "", MCPNone, "none", "fleet"},
		{"nothing", "", "", "", "", "", ""},
	} {
		set, source := ResolveMCP(c.flag, c.typ, c.project, c.fleet)
		if set != c.set || source != c.source {
			t.Errorf("%s: got %q from %q, want %q from %q", c.name, set, source, c.set, c.source)
		}
	}
}

func TestMCPDefaultResolvesANamedSetInsideTheHome(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "mcp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "mcp", "web.json"), []byte(`{"mcpServers":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := MCPDefault(home, "web")
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(filepath.Join(home, "mcp", "web.json"))
	if path != real {
		t.Fatalf("path = %q, want %q", path, real)
	}
	if path, err := MCPDefault(home, MCPNone); path != "" || err != nil {
		t.Fatalf("none = %q, %v", path, err)
	}
	if _, err := MCPDefault(home, "gone"); !errors.Is(err, ErrNoSet) {
		t.Fatalf("missing: err = %v", err)
	}
	for _, bad := range []string{"../x", "A", "a/b", ""} {
		if _, err := MCPDefault(home, bad); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "mcp default") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}
