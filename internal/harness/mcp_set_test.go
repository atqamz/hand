package harness

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func writeSet(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMCPFlagResolvesByShape(t *testing.T) {
	home := t.TempDir()
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	writeSet(t, filepath.Join(home, "mcp", "web.json"))
	writeSet(t, filepath.Join(home, "mcp", "none.json"))
	writeSet(t, filepath.Join(home, "mcp.json"))
	for value, want := range map[string]string{
		"":              "",
		"none":          "",
		"web":           filepath.Join(realHome, "mcp", "web.json"),
		"mcp.json":      filepath.Join(realHome, "mcp.json"),
		"mcp/web.json":  filepath.Join(realHome, "mcp", "web.json"),
		"mcp/none.json": filepath.Join(realHome, "mcp", "none.json"),
	} {
		if path, err := MCPFlag(home, value); path != want || err != nil {
			t.Fatalf("%q = %q, %v; want %q", value, path, err, want)
		}
	}
}

func TestMCPFlagNamesBothFormsWhenTheSetIsMissing(t *testing.T) {
	home := t.TempDir()
	writeSet(t, filepath.Join(home, "web"))
	_, err := MCPFlag(home, "web")
	want := "--mcp web: no set mcp/web.json (a path like mcp.json is also accepted)"
	if !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v", err)
	}
	if err := os.MkdirAll(filepath.Join(home, "mcp", "dir.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := MCPFlag(home, "dir"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "is not a file") {
		t.Fatalf("directory err = %v", err)
	}
	for _, bad := range []string{"../mcp.json", "/etc/mcp.json", "web_1", strings.Repeat("a", 65)} {
		if _, err := MCPFlag(home, bad); !errors.Is(err, state.ErrInvalid) || strings.Contains(err.Error(), "no set") {
			t.Fatalf("%q err = %v", bad, err)
		}
	}
}

func TestMCPSetRefusesALinkOutOfTheFleetHome(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	writeSet(t, filepath.Join(outside, "evil.json"))
	writeSet(t, filepath.Join(outside, "dir", "web.json"))
	writeSet(t, filepath.Join(home, "other", "ok.json"))
	if err := os.Mkdir(filepath.Join(home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "evil.json"), filepath.Join(home, "mcp", "evil.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(home, "other", "ok.json"), filepath.Join(home, "mcp", "ok.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := MCPSet(home, "evil"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "outside the fleet home") {
		t.Fatalf("file link err = %v", err)
	}
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	if path, err := MCPSet(home, "ok"); path != filepath.Join(realHome, "other", "ok.json") || err != nil {
		t.Fatalf("link inside = %q, %v", path, err)
	}
	if err := os.RemoveAll(filepath.Join(home, "mcp")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "dir"), filepath.Join(home, "mcp")); err != nil {
		t.Fatal(err)
	}
	if _, err := MCPSet(home, "web"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "outside the fleet home") {
		t.Fatalf("dir link err = %v", err)
	}
}

func TestMCPSetRefusesScratchByFileIdentity(t *testing.T) {
	home := t.TempDir()
	writeSet(t, filepath.Join(home, "scratch", "a1", "web.json"))
	writeSet(t, filepath.Join(home, "store", "a1", "web.json"))
	if err := os.Mkdir(filepath.Join(home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "scratch", "a1", "web.json"), filepath.Join(home, "mcp", "web.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := MCPSet(home, "web"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "scratch/") {
		t.Fatalf("file link err = %v", err)
	}
	if err := os.RemoveAll(filepath.Join(home, "mcp")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "scratch", "a1"), filepath.Join(home, "mcp")); err != nil {
		t.Fatal(err)
	}
	if _, err := MCPSet(home, "web"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "scratch/") {
		t.Fatalf("dir link err = %v", err)
	}
	if err := os.RemoveAll(filepath.Join(home, "scratch")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "store"), filepath.Join(home, "scratch")); err != nil {
		t.Fatal(err)
	}
	if _, err := MCPSet(home, "web"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "scratch/") {
		t.Fatalf("scratch as a link err = %v", err)
	}
}

func TestMCPSetNameReadsTheSetFromTheResolvedPath(t *testing.T) {
	home := t.TempDir()
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		filepath.Join(realHome, "mcp", "web.json"):          "web",
		filepath.Join(realHome, "mcp", "none.json"):         "",
		filepath.Join(realHome, "mcp", "Web.json"):          "",
		filepath.Join(realHome, "mcp", "web.txt"):           "",
		filepath.Join(realHome, "mcp", "sub", "web.json"):   "",
		filepath.Join(realHome, "mcp.json"):                 "",
		filepath.Join(realHome, "other", "mcp", "web.json"): "",
		filepath.Join(t.TempDir(), "mcp", "web.json"):       "",
	} {
		if got := MCPSetName(home, path); got != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
}

func TestMCPFlagReadsOnlyAValidNameAsASet(t *testing.T) {
	home := t.TempDir()
	writeSet(t, filepath.Join(home, "mcp", "zzz.json"))
	writeSet(t, filepath.Join(home, "mcp", "nul.json"))
	writeSet(t, filepath.Join(home, "mcp", "con.json"))
	for _, value := range []string{"Zzz", "ZZZ", "nul", "NUL", "con", "Con", "com1", "lpt9"} {
		path, err := MCPFlag(home, value)
		if path != "" || !errors.Is(err, state.ErrInvalid) || strings.Contains(err.Error(), "no set") {
			t.Fatalf("%q = %q, %v", value, path, err)
		}
	}
}
