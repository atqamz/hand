package harness

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func fillFixture(t *testing.T, harness string, own, account map[string]string) (func(string) string, Account) {
	t.Helper()
	home, folder := t.TempDir(), t.TempDir()
	for dir, files := range map[string]map[string]string{filepath.Join(home, "."+harness): own, folder: account} {
		for name, text := range files {
			path := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return func(name string) string {
		if name == "HOME" {
			return home
		}
		return ""
	}, Account{harness, "work", folder}
}

func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, _ := filepath.Rel(dir, path)
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			out[filepath.ToSlash(name)] = "-> " + target
			return err
		}
		b, err := os.ReadFile(path)
		out[filepath.ToSlash(name)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const ownSettings = `{
  "env": {"ANTHROPIC_API_KEY": "made-up-env-value"},
  "apiKeyHelper": "made-up-helper",
  "model": "opus",
  "statusLine": {"type": "command", "command": "made-up-status"},
  "permissions": {"allow": ["Bash"], "defaultMode": "bypassPermissions",
    "deny": ["Read(~/.claude/.credentials.json)", "Read(//etc/shadow)"], "ask": ["Bash(git push:*)"]},
  "hooks": {"PostToolUse": [{"matcher": "Bash", "hooks": [
      {"type": "command", "command": "scrub && echo \u001b[31m made-up-env-value", "timeout": 5},
      {"type": "command", "command": "notify"}]}],
    "Stop": [{"hooks": [{"type": "http", "url": "http://example.invalid", "headers": {"X-Key": "made-up-header"}}]}]},
  "attribution": {"commit": "", "pr": ""}
}`

func TestFillAddsOnlyWhatIsMissingAndOnlyOnce(t *testing.T) {
	t.Parallel()
	env, a := fillFixture(t, "claude", map[string]string{
		"CLAUDE.md": "mine", "rules/style.md": "mine", "settings.json": ownSettings,
		"skills/review/SKILL.md": "mine", "skills/synced/SKILL.md": "not this", "skills/.system/SKILL.md": "not this", "skills/both/SKILL.md": "mine",
		".credentials.json": "made-up-login", ".claude.json": "made-up-state",
	}, map[string]string{
		"skills/both/SKILL.md": "the account's own",
		".credentials.json":    "the account's login",
		".claude.json":         "the account's state",
		"settings.json":        `{"model": "sonnet", "permissions": {"deny": ["Read(//etc/shadow)"]}, "hooks": {"PostToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "notify"}]}]}}`,
	})
	before := tree(t, a.Folder)
	if got := Lacks(env, a); !slices.Equal(got, []string{"instructions", "rules"}) {
		t.Fatalf("lacks = %q", got)
	}
	f, err := PlanFill(env, a)
	if err != nil {
		t.Fatal(err)
	}
	if got := tree(t, a.Folder); !maps.Equal(got, before) {
		t.Fatalf("the plan wrote: %q", got)
	}
	plan, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"made-up-env-value", "made-up-header", "made-up-helper", "made-up-login", "made-up-state", "made-up-status", `\u001b`} {
		if strings.Contains(string(plan), secret) {
			t.Errorf("the plan shows %q: %s", secret, plan)
		}
	}
	if err := f.Apply(); err != nil {
		t.Fatal(err)
	}
	after := tree(t, a.Folder)
	own := filepath.Join(env("HOME"), ".claude")
	for name, want := range map[string]string{
		"CLAUDE.md":            "@~/.claude/CLAUDE.md\n",
		"rules":                "-> " + filepath.Join(own, "rules"),
		"skills/review":        "-> " + filepath.Join(own, "skills", "review"),
		"skills/both/SKILL.md": "the account's own",
		".credentials.json":    "the account's login",
		".claude.json":         "the account's state",
	} {
		if after[name] != want {
			t.Errorf("%s = %q, want %q", name, after[name], want)
		}
	}
	if len(after) != 7 {
		t.Errorf("the folder holds %q", slices.Sorted(maps.Keys(after)))
	}
	var got struct {
		Model       string
		Permissions map[string][]string
		Hooks       map[string][]struct {
			Matcher string
			Hooks   []map[string]any
		}
		Attribution map[string]string
		Env         any
	}
	if err := json.Unmarshal([]byte(after["settings.json"]), &got); err != nil {
		t.Fatal(err)
	}
	folder := filepath.ToSlash(a.Folder)
	again := "Read(//" + strings.TrimPrefix(strings.Replace(folder, ":", "", 1), "/") + "/.credentials.json)"
	if want := []string{"Read(//etc/shadow)", "Read(~/.claude/.credentials.json)", again}; !slices.Equal(got.Permissions["deny"], want) {
		t.Errorf("deny = %q, want %q", got.Permissions["deny"], want)
	}
	if got.Model != "sonnet" || got.Env != nil || got.Permissions["allow"] != nil || len(got.Permissions) != 2 || got.Attribution == nil {
		t.Errorf("settings = %s", after["settings.json"])
	}
	post := got.Hooks["PostToolUse"]
	if len(post) != 2 || len(post[1].Hooks) != 1 || post[1].Matcher != "Bash" || post[1].Hooks[0]["timeout"] != 5.0 || len(got.Hooks["Stop"]) != 1 {
		t.Errorf("hooks = %+v", got.Hooks)
	}
	if !strings.Contains(after["settings.json"], "scrub && echo") {
		t.Errorf("the command was rewritten: %s", after["settings.json"])
	}
	if got := Lacks(env, a); got != nil {
		t.Fatalf("lacks after = %q", got)
	}
	second, err := PlanFill(env, a)
	if err != nil {
		t.Fatal(err)
	}
	if second.New() {
		t.Fatalf("a second run adds: %+v", second)
	}
	if err := second.Apply(); err != nil || !maps.Equal(tree(t, a.Folder), after) {
		t.Fatalf("a second run changed the folder: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(own, "settings.json")); string(b) != ownSettings {
		t.Fatal("your own settings changed")
	}
}

func TestFillByHarnessAndState(t *testing.T) {
	t.Parallel()
	deny := `{"permissions": {"deny": ["Read(x)"]}}`
	for _, tc := range []struct {
		name, harness string
		own, account  map[string]string
		fault         string
		lacks, made   []string
	}{
		{name: "codex takes instructions and skills", harness: "codex",
			own:     map[string]string{"AGENTS.md": "a", "AGENTS.override.md": "b", "skills/s/SKILL.md": "c", "rules/allow.rules": "d", "config.toml": "e", "auth.json": "f", "hooks.json": "g"},
			account: map[string]string{},
			lacks:   []string{"instructions", "skills"}, made: []string{"AGENTS.md", "AGENTS.override.md", "skills/s"}},
		{name: "codex keeps its own instructions in force", harness: "codex",
			own:     map[string]string{"AGENTS.md": "a", "AGENTS.override.md": "b"},
			account: map[string]string{"AGENTS.md": "c"}},
		{name: "nothing of your own", harness: "claude", own: map[string]string{"settings.json": `{"model": "opus", "permissions": {"allow": ["Bash"]}}`}, account: map[string]string{}},
		{name: "a filled account keeps its own", harness: "claude", own: map[string]string{"CLAUDE.md": "a"}, account: map[string]string{"CLAUDE.md": "b"}},
		{name: "settings that are not an object", harness: "claude", own: map[string]string{"CLAUDE.md": "a", "settings.json": deny}, account: map[string]string{"settings.json": `[]`},
			fault: "is not a JSON object", lacks: []string{"instructions", "deny"}},
		{name: "your own settings are not JSON", harness: "claude", own: map[string]string{"CLAUDE.md": "a", "settings.json": `{`}, account: map[string]string{},
			fault: "is not a JSON object", lacks: []string{"instructions"}},
		{name: "a list that is not a list", harness: "claude", own: map[string]string{"settings.json": deny}, account: map[string]string{"settings.json": `{"permissions": {"deny": "Read(y)"}}`},
			fault: "permissions.deny is not", lacks: []string{"deny"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env, a := fillFixture(t, tc.harness, tc.own, tc.account)
			if got := Lacks(env, a); !slices.Equal(got, tc.lacks) {
				t.Errorf("lacks = %q, want %q", got, tc.lacks)
			}
			before := tree(t, a.Folder)
			f, err := PlanFill(env, a)
			if tc.fault != "" {
				if err == nil || !strings.Contains(err.Error(), tc.fault) || !maps.Equal(tree(t, a.Folder), before) {
					t.Fatalf("err = %v, folder %q", err, tree(t, a.Folder))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := f.Apply(); err != nil {
				t.Fatal(err)
			}
			var made []string
			for _, row := range f.Files {
				if row.State == FillMade {
					made = append(made, filepath.ToSlash(row.File))
				}
			}
			if !slices.Equal(made, tc.made) {
				t.Errorf("made = %q, want %q", made, tc.made)
			}
		})
	}
}

func TestFillLeavesALinkedSettingsFileAndALinkedSkillsFolderAlone(t *testing.T) {
	t.Parallel()
	env, a := fillFixture(t, "claude", map[string]string{"settings.json": `{"permissions": {"deny": ["Read(x)"]}}`, "skills/s/SKILL.md": "a"}, nil)
	elsewhere := t.TempDir()
	shared := filepath.Join(elsewhere, "settings.json")
	if err := os.WriteFile(shared, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"settings.json": shared, "skills": elsewhere} {
		if err := os.Symlink(target, filepath.Join(a.Folder, link)); err != nil {
			t.Skip("no symbolic links here:", err)
		}
	}
	f, err := PlanFill(env, a)
	if err != nil {
		t.Fatal(err)
	}
	if f.New() || len(f.Deny) != 1 || f.Deny[0].State != FillKept {
		t.Fatalf("plan = %+v", f)
	}
	if err := f.Apply(); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, elsewhere); !maps.Equal(got, map[string]string{"settings.json": `{}`}) {
		t.Fatalf("written through a link: %q", got)
	}
	if got := Lacks(env, a); got != nil {
		t.Fatalf("lacks %q, which the fill does not add", got)
	}
}

func TestFillDoesTheRestWhenALinkCannotBeMade(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder cannot be closed to writing here")
	}
	env, a := fillFixture(t, "claude", map[string]string{"CLAUDE.md": "a", "skills/s/SKILL.md": "b"}, map[string]string{})
	closed := filepath.Join(a.Folder, "skills")
	if err := os.Mkdir(closed, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	f, err := PlanFill(env, a)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Apply(); err == nil || !strings.Contains(err.Error(), "skills") {
		t.Fatalf("err = %v", err)
	}
	if got := tree(t, a.Folder); got["CLAUDE.md"] == "" || f.Files[1].State != FillFailed {
		t.Fatalf("folder %q, files %+v", got, f.Files)
	}
}

func TestADenyRuleOfYourOwnFolderNamesTheNewFolderToo(t *testing.T) {
	t.Parallel()
	home := filepath.Join(t.TempDir(), "me")
	under, outside := filepath.Join(home, ".secondhand", "accounts", "claude-work"), filepath.Join(filepath.Dir(home), "accounts", "work")
	out := "//" + strings.TrimPrefix(strings.Replace(filepath.ToSlash(outside), ":", "", 1), "/")
	own := filepath.ToSlash(home) + "/.claude/"
	for _, tc := range []struct{ folder, rule, want string }{
		{under, "Read(~/.claude/.credentials.json)", "Read(~/.secondhand/accounts/claude-work/.credentials.json)"},
		{under, `Bash(cat $HOME/.claude/.credentials.json*)`, `Bash(cat $HOME/.secondhand/accounts/claude-work/.credentials.json*)`},
		{under, "Read(/" + own + "x)", "Read(/" + filepath.ToSlash(under) + "/x)"},
		{under, "Read(~/.claude.json)", "Read(~/.claude.json)"},
		{under, "Read(~/.ssh/**)", "Read(~/.ssh/**)"},
		{outside, "Read(~/.claude/**)", "Read(" + out + "/**)"},
		{outside, "Bash(cat " + own + "x)", "Bash(cat " + filepath.ToSlash(outside) + "/x)"},
	} {
		if got := ruleFor(tc.rule, home, tc.folder); got != tc.want {
			t.Errorf("%s for %s = %s, want %s", tc.rule, tc.folder, got, tc.want)
		}
	}
}

func FuzzFillTakesFourSettingsEntriesAtMost(f *testing.F) {
	f.Add(ownSettings)
	f.Add(`{"permissions": {"deny": [], "ask": ["a"], "allow": ["b"]}, "Hooks": {}, "ENV": {"A": "b"}}`)
	f.Add(`{"hooks": {"Stop": [{"hooks": [{}]}]}, "env": {}, "env": {"A": "b"}, "permissions": null}`)
	f.Add(`{"attribution": null, "forceLoginMethod": "console", "autoMode": {}}`)
	f.Fuzz(func(t *testing.T, mine string) {
		env, a := fillFixture(t, "claude", map[string]string{"settings.json": mine}, nil)
		plan, err := PlanFill(env, a)
		if err == nil {
			err = plan.Apply()
		}
		got := tree(t, a.Folder)
		if err != nil || len(got) == 0 {
			if len(got) != 0 {
				t.Fatalf("%q was refused and wrote %q", mine, got)
			}
			return
		}
		var top map[string]json.RawMessage
		if err := json.Unmarshal([]byte(got["settings.json"]), &top); err != nil || len(got) != 1 {
			t.Fatalf("%q made %q: %v", mine, got, err)
		}
		for key, value := range top {
			if key != "permissions" && key != "hooks" && key != "attribution" {
				t.Fatalf("%q brought %q", mine, key)
			}
			if key == "permissions" {
				var lists map[string][]string
				if err := json.Unmarshal(value, &lists); err != nil {
					t.Fatalf("%q made permissions %s", mine, value)
				}
				for name := range lists {
					if name != "deny" && name != "ask" {
						t.Fatalf("%q brought permissions.%q", mine, name)
					}
				}
			}
		}
	})
}
