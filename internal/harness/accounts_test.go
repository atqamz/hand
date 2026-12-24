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

func TestLoadAccountsRefusesABadFile(t *testing.T) {
	t.Parallel()
	home, root := t.TempDir(), t.TempDir()
	quote := func(path string) string {
		b, err := json.Marshal(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	a, b := quote(filepath.Join(root, "a")), quote(filepath.Join(root, "b"))
	cases := []struct {
		file, why string
		kept      []string
	}{
		{`{"claude":{"work":` + a + `,"home":` + b + `},"codex":{}}`, "", []string{"claude work", "claude home"}},
		{"\ufeff" + `{"claude":{"work":` + a + `}}`, "", []string{"claude work"}},
		{`{"claude":`, "not JSON", nil},
		{`["work"]`, "want", nil},
		{`{"gemini":{"work":` + a + `}}`, "not claude or codex", nil},
		{`{"claude":["work"]}`, "names and folders", nil},
		{`{"claude":{"work":1}}`, "wants a folder path", nil},
		{`{"claude":{"work":"work"}}`, "not an absolute path", nil},
		{`{"claude":{"work":"~/.claude-work"}}`, "not an absolute path", nil},
		{`{"claude":{"default":` + a + `}}`, "cannot name", nil},
		{`{"claude":{"Work One":` + a + `}}`, "cannot name", nil},
		{`{"claude":{"work":` + a + `,"work":` + b + `}}`, "listed twice", []string{"claude work"}},
		{`{"claude":{"work":` + a + `},"codex":{"work":` + a + `}}`, "listed twice", []string{"claude work"}},
		{`{"claude":{"work":` + quote(filepath.Join(home, ".claude")) + `}}`, "default login", nil},
		{`{"codex":{"work":` + quote(filepath.Join(home, ".codex")+string(filepath.Separator)) + `}}`, "default login", nil},
	}
	real, link := filepath.Join(root, "real"), filepath.Join(root, "link")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err == nil {
		cases = append(cases, struct {
			file, why string
			kept      []string
		}{`{"claude":{"work":` + quote(real) + `,"home":` + quote(link) + `}}`, "listed twice", []string{"claude work"}})
	}
	for _, c := range cases {
		if err := os.WriteFile(filepath.Join(root, AccountsFile), []byte(c.file), 0o600); err != nil {
			t.Fatal(err)
		}
		accounts, err := LoadAccounts(func(name string) string { return map[string]string{"HOME": home, "SECONDHAND_HOME": root}[name] })
		var kept []string
		for _, account := range accounts {
			kept = append(kept, account.Harness+" "+account.Name)
		}
		bad := errors.Is(err, state.ErrInvalid) && strings.Contains(err.Error(), c.why)
		if !slices.Equal(kept, c.kept) || c.why == "" && err != nil || c.why != "" && !bad {
			t.Errorf("%s: accounts %q, err %v", c.file, kept, err)
		}
	}
}

func TestAccountFolderVariableReadsAsUnset(t *testing.T) {
	t.Parallel()
	root, listed, unlisted := t.TempDir(), t.TempDir(), t.TempDir()
	b, err := json.Marshal(map[string]map[string]string{"claude": {"work": listed}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, AccountsFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"SECONDHAND_HOME": root, "CLAUDE_CONFIG_DIR": listed, "CODEX_HOME": unlisted}
	getenv, _ := DefaultEnv(func(name string) string { return vars[name] }, func() []string { return nil })
	if claude, codex := getenv("CLAUDE_CONFIG_DIR"), getenv("CODEX_HOME"); claude != "" || codex != unlisted {
		t.Fatalf("CLAUDE_CONFIG_DIR = %q, CODEX_HOME = %q; want the listed folder unset and the other kept", claude, codex)
	}
	removed := t.TempDir()
	shell := map[string]string{"SECONDHAND_HOME": root, "CLAUDE_CONFIG_DIR": unlisted, "ANTHROPIC_CONFIG_DIR": filepath.Join(unlisted, "profile"), "CODEX_HOME": unlisted}
	inside := func(environ []string) (func(string) string, func() []string) {
		return DefaultEnv(func(name string) string {
			for _, kv := range environ {
				if n, v, _ := strings.Cut(kv, "="); n == name {
					return v
				}
			}
			return ""
		}, func() []string { return environ })
	}
	for _, harness := range []string{"claude", "codex"} {
		var environ []string
		for name, value := range shell {
			environ = append(environ, name+"="+value)
		}
		for _, folder := range []string{listed, removed} {
			_, left := inside(environ)
			environ = AccountEnviron(left(), harness, folder)
		}
		getenv, left := inside(environ)
		for name, want := range shell {
			if v := getenv(name); v != want || !slices.Contains(left(), name+"="+want) {
				t.Errorf("%s from inside a %s account reads as %q, want %q as in the shell", name, harness, v, want)
			}
		}
	}
	for _, harness := range []string{"claude", "codex"} {
		environ := AccountEnviron([]string{"SECONDHAND_HOME=" + root, "CLAUDE_CONFIG_DIR=" + listed}, harness, removed)
		lookup := func(name string) string {
			for _, kv := range environ {
				if n, v, _ := strings.Cut(kv, "="); n == name {
					return v
				}
			}
			return ""
		}
		getenv, left := DefaultEnv(lookup, func() []string { return environ })
		for _, name := range []string{AccountVar(harness), "ANTHROPIC_CONFIG_DIR"} {
			if v := getenv(name); v != "" || slices.ContainsFunc(left(), func(kv string) bool { return strings.HasPrefix(kv, name+"=") }) {
				t.Errorf("%s of an account that is no longer listed still reads as set: %q", name, v)
			}
		}
	}
}
