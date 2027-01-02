package harness

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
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
		{`{"omp":{"work":{"dir":1}},"claude":{"work":` + a + `},"opencode":[null],"omp":"x"}`, "", []string{"claude work"}},
		{`{"omp":{},"claude":{"work":"work"}}`, "not an absolute path", nil},
		{`{"Claude":{"work":` + a + `}}`, "not claude or codex", nil},
		{`{"":{}}`, "not claude or codex", nil},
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

func TestOnlyAClaudeFolderNotedDoneHasAnsweredTheFirstQuestions(t *testing.T) {
	const done = `{"hasCompletedOnboarding":true,"theme":"auto"}`
	for _, row := range []struct {
		name, harness string
		files         map[string]string
		want          bool
	}{
		{"an empty folder", "claude", nil, false},
		{"what the status command leaves", "claude", map[string]string{".claude.json": `{"machineID":"m"}`}, false},
		{"not yet done", "claude", map[string]string{".claude.json": `{"hasCompletedOnboarding":false}`}, false},
		{"done", "claude", map[string]string{".claude.json": done}, true},
		{"a broken file", "claude", map[string]string{".claude.json": `{"hasCompletedOnboarding":true`}, false},
		{"done under the older name", "claude", map[string]string{".config.json": done}, true},
		{"the older name wins", "claude", map[string]string{".config.json": `{}`, ".claude.json": done}, false},
		{"an empty older file", "claude", map[string]string{".config.json": "", ".claude.json": done}, true},
		{"codex asks none", "codex", nil, true},
	} {
		dir := t.TempDir()
		for name, text := range row.files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := FirstQuestionsAnswered(Account{Harness: row.harness, Name: "work", Folder: dir}); got != row.want {
			t.Errorf("%s = %t, want %t", row.name, got, row.want)
		}
	}
}

func TestDefaultInsideAnAccountReadsAsInTheShell(t *testing.T) {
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
	for i, name := range []string{"ANTHROPIC_PROFILE", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID", "ANTHROPIC_IDENTITY_TOKEN_FILE", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_SECURESTORAGE_CONFIG_DIR"} {
		shell[name] = strconv.Itoa(i)
	}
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
	for harness, keys := range map[string][]string{"claude": {"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "AWS_BEARER_TOKEN_BEDROCK", "ANTHROPIC_FOUNDRY_API_KEY", "ANTHROPIC_FOUNDRY_AUTH_TOKEN", "ANTHROPIC_AWS_API_KEY", "ANTHROPIC_IDENTITY_TOKEN"}, "codex": {"CODEX_API_KEY", "CODEX_ACCESS_TOKEN"}} {
		var environ, secrets []string
		for _, key := range keys {
			secrets = append(secrets, key+"=secret")
		}
		for name, value := range shell {
			environ = append(environ, name+"="+value)
		}
		for _, folder := range []string{listed, removed} {
			_, left := inside(environ)
			environ = AccountEnviron(append(left(), secrets...), harness, folder)
			if slices.ContainsFunc(environ, func(kv string) bool { return strings.HasSuffix(kv, "=secret") }) {
				t.Errorf("the key of the shell is in the %s account's environment: %q", harness, environ)
			}
		}
		getenv, left := inside(environ)
		for name, want := range shell {
			if v := getenv(name); v != want || !slices.Contains(left(), name+"="+want) {
				t.Errorf("%s from inside a %s account reads as %q, want %q as in the shell", name, harness, v, want)
			}
		}
	}
	added := AccountEnviron([]string{"SECONDHAND_HOME=" + root, "ANTHROPIC_PROFILE=shell", "HAND_ACCOUNT_PREVIOUS_CLAUDE_CODE_USE_VERTEX=stale"}, "claude", listed)
	getenv, left := inside(append(added, "ANTHROPIC_PROFILE=account"))
	if getenv("ANTHROPIC_PROFILE") != "shell" || !slices.Contains(left(), "ANTHROPIC_PROFILE=shell") || slices.Contains(left(), "ANTHROPIC_PROFILE=account") {
		t.Errorf("a profile that the account's session added reached default: %q", left())
	}
	if v := getenv("CLAUDE_CODE_USE_VERTEX"); v != "" {
		t.Errorf("a choice that the shell no longer has came back as %q", v)
	}
	outside := []string{"SECONDHAND_HOME=" + root, "ANTHROPIC_PROFILE=own", "HAND_ACCOUNT_PREVIOUS_ANTHROPIC_PROFILE=stale"}
	if getenv, left := inside(outside); getenv("ANTHROPIC_PROFILE") != "own" || !slices.Equal(left(), outside) {
		t.Errorf("a saved profile replaced the one of a shell outside an account: %q", left())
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
	envFold = true
	t.Cleanup(func() { envFold = runtime.GOOS == "windows" })
	mixed := AccountEnviron([]string{"SECONDHAND_HOME=" + root, "Anthropic_Profile=shell"}, "claude", listed)
	getenv, left = inside(append(mixed, "Anthropic_Profile=account"))
	if getenv("Anthropic_Profile") != "shell" || slices.Contains(left(), "Anthropic_Profile=account") {
		t.Errorf("a choice in another case, which Windows reads as the same, was not restored: %q", left())
	}
}
