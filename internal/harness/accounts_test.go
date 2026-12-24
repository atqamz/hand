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
