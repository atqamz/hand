package cli_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
)

func accountMain(args []string) int {
	p := fakebin.Params()
	fakebin.Append(p["log"], strings.Join(args, " "))
	for _, name := range strings.Fields(p["keys"]) {
		if os.Getenv(name) != "" {
			return 0
		}
	}
	if _, err := os.Stat(filepath.Join(os.Getenv(p["var"]), "signed")); err != nil {
		return 1
	}
	return 0
}

func writeAccounts(t *testing.T, h *harness, file map[string]map[string]string) {
	t.Helper()
	b, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func rowState(out, row string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "  "+row+",") {
			return l[strings.LastIndex(l, ",")+1:]
		}
	}
	return ""
}

func TestAccountChecksEachFolderByItself(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	tools := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	keys := map[string]string{
		"claude": "ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN CLAUDE_CODE_OAUTH_TOKEN ANTHROPIC_PROFILE ANTHROPIC_FEDERATION_RULE_ID ANTHROPIC_ORGANIZATION_ID CLAUDE_CODE_USE_BEDROCK CLAUDE_CODE_USE_VERTEX CLAUDE_CODE_USE_FOUNDRY CLAUDE_CODE_USE_MANTLE CLAUDE_CODE_USE_ANTHROPIC_AWS",
		"codex":  "CODEX_API_KEY CODEX_ACCESS_TOKEN",
	}
	for name, variable := range map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"} {
		fakebin.Install(t, tools, name, "account", map[string]string{"log": calls, "keys": keys[name], "var": variable})
		for _, key := range strings.Fields(keys[name]) {
			h.vars[key] = "1"
		}
	}
	h.vars["PATH"], h.vars["HOME"] = tools, t.TempDir()

	out := h.ok("account")
	has(t, "account without the file", out, "accounts: 0\n", "accounts.json")

	signed, empty, other := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(signed, "signed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	typo := filepath.Join(t.TempDir(), "typo")
	writeAccounts(t, h, map[string]map[string]string{"claude": {"a": signed, "b": empty, "typo": typo}, "codex": {"c": other}})
	h.vars["CLAUDE_CONFIG_DIR"] = empty
	out = h.ok("account")
	for row, want := range map[string]string{"claude,a": "ok", "claude,b": "not signed in", "claude,typo": "no folder", "codex,c": "not signed in"} {
		if got := rowState(out, row); got != want {
			t.Errorf("%s = %q, want %q in %q", row, got, want, out)
		}
	}
	has(t, "account", out, "CLAUDE_CONFIG_DIR here names claude (b)")
	if _, err := os.Stat(typo); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a wrong path was created: %v", err)
	}
	if got, _ := os.ReadFile(calls); strings.Count(string(got), "\n") != 3 {
		t.Fatalf("status calls = %q, want one for each folder that exists", got)
	}

	writeAccounts(t, h, map[string]map[string]string{"claude": {"a": "relative"}})
	if _, errOut, code := h.run("account"); code == 0 || !strings.Contains(errOut, "not an absolute path") {
		t.Fatalf("a bad file: exit %d: %s", code, errOut)
	}
}

func TestDoctorAddsRowsOnlyForListedAccounts(t *testing.T) {
	fx := newDoctorFixture(t)
	plain, _, _ := fx.h.run("doctor")
	writeAccounts(t, fx.h, map[string]map[string]string{"claude": {"typo": filepath.Join(t.TempDir(), "typo"), "bad": "relative"}})
	out, _, _ := fx.h.run("doctor")
	before, rows := checkRows(t, plain), checkRows(t, out)
	added := slices.DeleteFunc(slices.Sorted(maps.Keys(rows)), func(name string) bool { _, had := before[name]; return had })
	if want := []string{"accounts", "signed in claude (typo)"}; !slices.Equal(added, want) {
		t.Fatalf("added rows = %q, want %q in %q", added, want, out)
	}
	if row := rows["accounts"]; row[0] != "fail" || !strings.Contains(row[1], "not an absolute path") {
		t.Fatalf("accounts = %q", row)
	}
	if row := rows["signed in claude (typo)"]; row[0] != "warn" || !strings.Contains(row[1], "no folder") {
		t.Fatalf("signed in claude (typo) = %q", row)
	}
}

func TestRunKeepsAListedFolderVariable(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": folder}})
	h.vars["CLAUDE_CONFIG_DIR"] = folder
	has(t, "run", h.ok("run", "--", self, "__run_helper__", "getenv", "CLAUDE_CONFIG_DIR"), "CLAUDE_CONFIG_DIR="+folder+"\n")
}
