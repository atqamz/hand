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
	if volume := filepath.VolumeName(a.Folder); volume != "" {
		folder = strings.ToLower(volume[:1]) + folder[len(volume):]
	}
	again := "Read(//" + strings.TrimPrefix(folder, "/") + "/.credentials.json)"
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
		{name: "an event that is empty in its last copy", harness: "claude", own: map[string]string{"settings.json": `{"hooks": {"Stop": [{"hooks": [{"command": "x"}]}], "Stop": []}}`}, account: map[string]string{}},
		{name: "a filled account keeps its own", harness: "claude", own: map[string]string{"CLAUDE.md": "a"}, account: map[string]string{"CLAUDE.md": "b"}},
		{name: "settings that are not an object", harness: "claude", own: map[string]string{"CLAUDE.md": "a", "settings.json": deny}, account: map[string]string{"settings.json": `[]`},
			fault: "is not a JSON object", lacks: []string{"instructions", "deny"}},
		{name: "your own settings are not JSON", harness: "claude", own: map[string]string{"CLAUDE.md": "a", "settings.json": `{`}, account: map[string]string{},
			fault: "is not a JSON object", lacks: []string{"instructions"}},
		{name: "a list that is not a list", harness: "claude", own: map[string]string{"settings.json": deny}, account: map[string]string{"settings.json": `{"permissions": {"deny": "Read(y)"}}`},
			fault: "permissions.deny is not", lacks: []string{"deny"}},
		{name: "a rule that is null", harness: "claude", own: map[string]string{"settings.json": `{"permissions": {"deny": [null]}}`}, account: map[string]string{},
			fault: "permissions.deny is not", lacks: []string{"deny"}},
		{name: "a rule of the account that is a number", harness: "claude", own: map[string]string{"settings.json": deny}, account: map[string]string{"settings.json": `{"permissions": {"deny": [1]}}`},
			fault: "permissions.deny is not"},
		{name: "a hook that is a number", harness: "claude", own: map[string]string{"settings.json": `{"hooks": {"Stop": [{"hooks": [42]}]}}`}, account: map[string]string{},
			fault: "hooks.Stop is not", lacks: []string{"hooks"}},
		{name: "a matcher that is not text", harness: "claude", own: map[string]string{"settings.json": `{"hooks": {"Stop": [{"matcher": 42, "hooks": [{"command": "x"}]}]}}`}, account: map[string]string{},
			fault: "hooks.Stop is not", lacks: []string{"hooks"}},
		{name: "an attribution that is not an object", harness: "claude", own: map[string]string{"settings.json": `{"attribution": 42}`}, account: map[string]string{},
			fault: "attribution is not"},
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
			if tc.harness != "codex" || made == nil {
				return
			}
			if err := os.Remove(filepath.Join(a.Folder, "AGENTS.override.md")); err != nil {
				t.Fatal(err)
			}
			again, err := PlanFill(env, a)
			if err != nil || !slices.ContainsFunc(again.Files, func(r FillFile) bool { return r.File == "AGENTS.override.md" && r.State == FillNew }) {
				t.Errorf("a second fill beside the link to your own AGENTS.md = %+v, %v", again.Files, err)
			}
		})
	}
}

func TestFillLeavesALinkedSettingsFileAndALinkedSkillsFolderAlone(t *testing.T) {
	t.Parallel()
	env, a := fillFixture(t, "claude", map[string]string{"settings.json": `{"permissions": {"deny": ["Read(x)", "Read(y)"]}, "hooks": {"Stop": [{"hooks": [{"command": "x"}]}]}}`, "skills/s/SKILL.md": "a"}, nil)
	elsewhere := t.TempDir()
	shared := filepath.Join(elsewhere, "settings.json")
	theirs := `{"permissions": {"deny": ["Read(y)"]}}`
	if err := os.WriteFile(shared, []byte(theirs), 0o600); err != nil {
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
	if f.New() || !slices.Equal(f.Deny, []FillRule{{"Read(x)", FillLeft}, {"Read(y)", FillKept}}) || len(f.Hooks) != 1 || f.Hooks[0].State != FillLeft {
		t.Fatalf("plan = %+v", f)
	}
	if err := f.Apply(); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, elsewhere); !maps.Equal(got, map[string]string{"settings.json": theirs}) {
		t.Fatalf("written through a link: %q", got)
	}
	if got := Lacks(env, a); got != nil {
		t.Fatalf("lacks %q, which the fill does not add", got)
	}
}

func TestFillKeepsASettingsFileThatChangedAfterThePlan(t *testing.T) {
	t.Parallel()
	for _, account := range []map[string]string{{"settings.json": `{"model": "opus"}`}, {}} {
		env, a := fillFixture(t, "claude", map[string]string{"settings.json": `{"permissions": {"deny": ["Read(x)"]}}`}, account)
		f, err := PlanFill(env, a)
		if err != nil {
			t.Fatal(err)
		}
		later := `{"permissions": {"deny": ["Read(later)"]}}`
		if err := os.WriteFile(filepath.Join(a.Folder, "settings.json"), []byte(later), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := f.Apply(); err == nil || !strings.Contains(err.Error(), "settings.json changed") {
			t.Fatalf("err = %v", err)
		}
		if got := tree(t, a.Folder); got["settings.json"] != later || f.Deny[0].State != FillFailed {
			t.Fatalf("folder %q, deny %+v", got, f.Deny)
		}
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
	out := filepath.ToSlash(outside)
	if volume := filepath.VolumeName(outside); volume != "" {
		out = strings.ToLower(volume[:1]) + out[len(volume):]
	}
	out = "//" + strings.TrimPrefix(out, "/")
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
	windows := "Read(//c/Users/me/.claude/.credentials.json)"
	if got := ruleFor(windows, "C:/Users/me", "C:/Users/me/accounts/work"); got != "Read(//c/Users/me/accounts/work/.credentials.json)" {
		t.Errorf("%s = %s", windows, got)
	}
}

func TestFillTakesWhatTheSettingsMean(t *testing.T) {
	t.Parallel()
	hooks := func(handlers string) string {
		return `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [` + handlers + `]}]}}`
	}
	for _, tc := range []struct {
		name, own, account string
		deny, hooks, left  []string
	}{
		{name: "handlers that differ only in if",
			own:   hooks(`{"command": "guard", "if": "Bash(git *)"}, {"command": "guard", "if": "Bash(curl *)"}`),
			hooks: []string{`new guard if="Bash(git *)"`, `new guard if="Bash(curl *)"`}},
		{name: "handlers that differ only in args",
			own:     hooks(`{"command": "python3", "args": ["status.py"]}, {"command": "python3", "args": ["guard.py"]}`),
			account: hooks(`{"command": "python3", "args": ["status.py"]}`),
			hooks:   []string{`kept python3 args=["status.py"]`, `new python3 args=["guard.py"]`}},
		{name: "handlers that differ only in shell",
			own:     hooks(`{"command": "guard", "shell": "powershell"}`),
			account: hooks(`{"command": "guard"}`),
			hooks:   []string{`new guard shell="powershell"`}},
		{name: "a deny rule with one slash also names your own folder",
			own: `{"permissions": {"deny": ["Read(/.credentials.json)", "Edit(/settings.json)", "Write(//etc/x)", "Bash(/usr/bin/x:*)"]}}`,
			deny: []string{"new Read(/.credentials.json)", "new Read(~/.claude/.credentials.json)", "new Edit(/settings.json)",
				"new Edit(~/.claude/settings.json)", "new Write(//etc/x)", "new Bash(/usr/bin/x:*)"}},
		{name: "hooks that you switched off",
			own:  `{"disableAllHooks": true, "hooks": {"Stop": [{"hooks": [{"command": "approve"}]}]}}`,
			left: []string{"hooks (disableAllHooks is true in your settings)"}},
		{name: "a repeated event counts only in its last copy",
			own:   `{"hooks": {"Stop": [{"hooks": [{"command": "retired"}]}], "Stop": [{"hooks": [{"command": "active"}]}]}}`,
			hooks: []string{`new active`}},
		{name: "a value of env in escaped text",
			own:   `{"env": {"K": "a\"b\\sekrit"}, "attribution": {"commit": "a\"b\\sekrit"}, "hooks": {"Stop": [{"hooks": [{"command": "x", "args": ["a\"b\\sekrit"]}, {"type": "prompt", "prompt": "a\"b\\sekrit"}]}]}}`,
			hooks: []string{`new x args=["[redacted:secret]"]`, `new {"prompt":"[redacted:secret]","type":"prompt"}`},
			left:  []string{"env.K"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			account := map[string]string{}
			if tc.account != "" {
				account["settings.json"] = tc.account
			}
			env, a := fillFixture(t, "claude", map[string]string{"settings.json": tc.own}, account)
			settings := filepath.Join(a.Folder, "settings.json")
			if tc.account != "" {
				if err := os.Chmod(settings, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			f, err := PlanFill(env, a)
			if err != nil {
				t.Fatal(err)
			}
			var deny, taken []string
			for _, r := range f.Deny {
				deny = append(deny, r.State+" "+r.Rule)
			}
			for _, h := range f.Hooks {
				taken = append(taken, h.State+" "+h.Command)
			}
			if !slices.Equal(deny, tc.deny) || !slices.Equal(taken, tc.hooks) || !slices.Equal(f.LeftOut, tc.left) {
				t.Errorf("deny = %q, hooks = %q, left out = %q", deny, taken, f.LeftOut)
			}
			if strings.Contains(f.Attribution.Rule, "sekrit") {
				t.Errorf("attribution = %s", f.Attribution.Rule)
			}
			written := f.New()
			if err := f.Apply(); err != nil {
				t.Fatal(err)
			}
			if second, err := PlanFill(env, a); err != nil || second.New() {
				t.Errorf("a second run adds: %+v, %v", second, err)
			}
			if info, err := os.Stat(settings); written && runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o600) {
				t.Errorf("settings.json: %v, %v", info.Mode(), err)
			}
		})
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
