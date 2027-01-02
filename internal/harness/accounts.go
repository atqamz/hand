package harness

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/state"
)

const (
	AccountsFile  = "accounts.json"
	accountMarker = "HAND_ACCOUNT_FOLDER"
	accountKept   = "HAND_ACCOUNT_PREVIOUS_"
)

type Account struct{ Harness, Name, Folder string }

var accountVars = map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"}

var accountKeys = map[string][]string{
	"claude": {"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "AWS_BEARER_TOKEN_BEDROCK", "ANTHROPIC_FOUNDRY_API_KEY", "ANTHROPIC_FOUNDRY_AUTH_TOKEN", "ANTHROPIC_AWS_API_KEY", "ANTHROPIC_IDENTITY_TOKEN"},
	"codex":  {"CODEX_API_KEY", "CODEX_ACCESS_TOKEN"},
}

var claudeChoices = []string{"ANTHROPIC_PROFILE", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID", "ANTHROPIC_IDENTITY_TOKEN_FILE", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_SECURESTORAGE_CONFIG_DIR"}

var envFold = runtime.GOOS == "windows"

func sameVar(a, b string) bool { return a == b || envFold && strings.EqualFold(a, b) }

func AccountVar(harness string) string { return accountVars[harness] }

func AccountsPath(getenv func(string) string) (string, error) {
	root, err := fleet.LookupRoot(getenv)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, AccountsFile), nil
}

func UnknownAccounts(harness string) error {
	if accountVars[harness] != "" {
		return nil
	}
	return fmt.Errorf("this Hand does not know %s accounts", harness)
}

func LoadAccounts(getenv func(string) string) ([]Account, error) {
	accounts, _, err := ReadAccounts(getenv)
	return accounts, err
}

func ReadAccounts(getenv func(string) string) (accounts []Account, skipped []string, err error) {
	path, err := AccountsPath(getenv)
	if err != nil {
		return nil, nil, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	accounts, skipped, err = parseAccounts(b, getenv("HOME"))
	if err != nil {
		err = fmt.Errorf("%w: %s: %v", state.ErrInvalid, path, err)
	}
	return accounts, skipped, err
}

func parseAccounts(b []byte, home string) (accounts []Account, skipped []string, first error) {
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	if !json.Valid(b) {
		return nil, nil, errors.New("not JSON")
	}
	bad := func(format string, args ...any) {
		if first == nil {
			first = fmt.Errorf(format, args...)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, _ := dec.Token(); t != json.Delim('{') {
		return nil, nil, errors.New(`want {"claude":{"NAME":"FOLDER"}}`)
	}
	seen := map[string]bool{}
	for dec.More() {
		t, _ := dec.Token()
		harness, _ := t.(string)
		if accountVars[harness] == "" {
			switch {
			case !state.ValidProjectName(harness):
				bad("%q is not claude or codex", harness)
			case !slices.Contains(skipped, harness):
				skipped = append(skipped, harness)
			}
			_ = dec.Decode(new(json.RawMessage))
			continue
		}
		if t, _ := dec.Token(); t != json.Delim('{') {
			bad("%s wants names and folders", harness)
			return accounts, skipped, first
		}
		for dec.More() {
			t, _ := dec.Token()
			name, _ := t.(string)
			var folder string
			if err := dec.Decode(&folder); err != nil {
				bad("%s %q wants a folder path", harness, name)
				continue
			}
			key := harness + " " + name
			switch {
			case name == "default" || !state.ValidProjectName(name):
				bad("%q cannot name an account: use a-z, 0-9 and -, and not default", name)
			case seen[key]:
				bad("%s %s is listed twice", harness, name)
			case !filepath.IsAbs(folder):
				bad("%s %s: %q is not an absolute path", harness, name, folder)
			case home != "" && (SameFolder(folder, filepath.Join(home, ".claude")) || SameFolder(folder, filepath.Join(home, ".codex"))):
				bad("%s %s: %s is the default login's folder", harness, name, folder)
			case slices.ContainsFunc(accounts, func(a Account) bool { return SameFolder(a.Folder, folder) }):
				bad("%s is listed twice", folder)
			default:
				seen[key] = true
				accounts = append(accounts, Account{harness, name, filepath.Clean(folder)})
			}
		}
		_, _ = dec.Token()
	}
	return accounts, skipped, first
}

func SameFolder(a, b string) bool {
	if sameVar(filepath.Clean(a), filepath.Clean(b)) {
		return true
	}
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func NamedAccount(getenv func(string) string, name, value string) (Account, bool) {
	if value == "" || !sameVar(name, "CLAUDE_CONFIG_DIR") && !sameVar(name, "CODEX_HOME") {
		return Account{}, false
	}
	accounts, _ := LoadAccounts(getenv)
	i := slices.IndexFunc(accounts, func(a Account) bool { return SameFolder(a.Folder, value) })
	if i < 0 {
		return Account{}, false
	}
	return accounts[i], true
}

func accountSet(getenv func(string) string, name, value string) bool {
	if sameVar(name, "ANTHROPIC_CONFIG_DIR") {
		if filepath.Base(value) != "anthropic" {
			return false
		}
		name, value = "CLAUDE_CONFIG_DIR", filepath.Dir(value)
	}
	if value == "" || !sameVar(name, "CLAUDE_CONFIG_DIR") && !sameVar(name, "CODEX_HOME") {
		return false
	}
	if marker := getenv(accountMarker); marker != "" && SameFolder(marker, value) {
		return true
	}
	_, named := NamedAccount(getenv, name, value)
	return named
}

func keptFolder(getenv func(string) string, name string) string {
	v := getenv(accountKept + name)
	if accountSet(getenv, name, v) {
		return ""
	}
	return v
}

func shellChoice(getenv func(string) string, name string) string {
	i := slices.IndexFunc(claudeChoices, func(c string) bool { return sameVar(name, c) })
	if i < 0 {
		return ""
	}
	v := getenv(accountKept + claudeChoices[i])
	if v == "" || !accountSet(getenv, "CLAUDE_CONFIG_DIR", getenv("CLAUDE_CONFIG_DIR")) {
		return ""
	}
	return v
}

func DefaultEnv(getenv func(string) string, environ func() []string) (func(string) string, func() []string) {
	return func(name string) string {
			v := getenv(name)
			if accountSet(getenv, name, v) {
				return keptFolder(getenv, name)
			}
			return cmp.Or(shellChoice(getenv, name), v)
		}, func() []string {
			out := []string{}
			for _, name := range claudeChoices {
				if v := shellChoice(getenv, name); v != "" {
					out = append(out, name+"="+v)
				}
			}
			for _, kv := range environ() {
				name, value, _ := strings.Cut(kv, "=")
				if shellChoice(getenv, name) != "" {
					continue
				}
				if !accountSet(getenv, name, value) {
					out = append(out, kv)
				} else if kept := keptFolder(getenv, strings.ToUpper(name)); kept != "" {
					out = append(out, name+"="+kept)
				}
			}
			return out
		}
}

func StartRefusal(getenv func(string) string, environ []string) error {
	var set []string
	for _, harness := range []string{"claude", "codex"} {
		if slices.ContainsFunc(environ, func(kv string) bool {
			name, value, _ := strings.Cut(kv, "=")
			return value != "" && sameVar(name, accountVars[harness])
		}) {
			set = append(set, accountVars[harness])
		}
	}
	if len(set) == 0 {
		return nil
	}
	if _, err := LoadAccounts(getenv); err != nil {
		return fmt.Errorf("%w: accounts.json has a fault, which `hand account` shows; Hand starts nothing until you fix the file or unset %s", state.ErrConflict, strings.Join(set, " and "))
	}
	return nil
}

func AccountEnviron(environ []string, harness, folder string) []string {
	if folder == "" {
		return environ
	}
	saved := []string{accountVars[harness]}
	if harness == "claude" {
		saved = append(append(saved, "ANTHROPIC_CONFIG_DIR"), claudeChoices...)
	}
	drop := append([]string{accountMarker}, accountKeys[harness]...)
	var kept []string
	for _, name := range saved {
		drop = append(drop, name, accountKept+name)
		i := slices.IndexFunc(environ, func(kv string) bool {
			n, _, _ := strings.Cut(kv, "=")
			return sameVar(n, name)
		})
		if i >= 0 {
			if _, value, _ := strings.Cut(environ[i], "="); value != "" {
				kept = append(kept, accountKept+name+"="+value)
			}
		}
	}
	out := slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc(drop, func(d string) bool { return sameVar(name, d) })
	})
	out = append(append(out, kept...), accountVars[harness]+"="+folder, accountMarker+"="+folder)
	if harness == "claude" {
		out = append(out, "ANTHROPIC_CONFIG_DIR="+filepath.Join(folder, "anthropic"))
	}
	return out
}

func FirstQuestionsAnswered(a Account) bool {
	if a.Harness != "claude" {
		return true
	}
	b, err := os.ReadFile(filepath.Join(a.Folder, ".config.json"))
	if err != nil || len(b) == 0 {
		b, err = os.ReadFile(filepath.Join(a.Folder, ".claude.json"))
	}
	var noted struct {
		Done bool `json:"hasCompletedOnboarding"`
	}
	return err == nil && json.Unmarshal(b, &noted) == nil && noted.Done
}

func AccountFolder(getenv func(string) string, harness, name string) string {
	if name == "" || name == state.DefaultAccount {
		return ""
	}
	accounts, _ := LoadAccounts(getenv)
	i := slices.IndexFunc(accounts, func(a Account) bool { return a.Harness == harness && a.Name == name })
	if i < 0 {
		return ""
	}
	return accounts[i].Folder
}
