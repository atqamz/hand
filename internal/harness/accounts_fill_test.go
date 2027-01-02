package harness

import (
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

func TestFillAddsOnlyWhatIsMissingAndOnlyOnce(t *testing.T) {
	t.Parallel()
	env, a := fillFixture(t, "claude", map[string]string{
		"CLAUDE.md": "mine", "rules/style.md": "mine", "settings.json": `{"env": {"ANTHROPIC_API_KEY": "made-up"}}`,
		"skills/review/SKILL.md": "mine", "skills/synced/SKILL.md": "not this", "skills/.system/SKILL.md": "not this", "skills/both/SKILL.md": "mine",
		".credentials.json": "made-up-login", ".claude.json": "made-up-state",
	}, map[string]string{
		"skills/both/SKILL.md": "the account's own",
		".credentials.json":    "the account's login",
		".claude.json":         "the account's state",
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
	if len(after) != 6 {
		t.Errorf("the folder holds %q", slices.Sorted(maps.Keys(after)))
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
}

func TestFillByHarnessAndState(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, harness string
		own, account  map[string]string
		lacks, made   []string
	}{
		{name: "codex takes instructions and skills", harness: "codex",
			own:     map[string]string{"AGENTS.md": "a", "AGENTS.override.md": "b", "skills/s/SKILL.md": "c", "rules/allow.rules": "d", "config.toml": "e", "auth.json": "f", "hooks.json": "g"},
			account: map[string]string{},
			lacks:   []string{"instructions", "skills"}, made: []string{"AGENTS.md", "AGENTS.override.md", "skills/s"}},
		{name: "codex keeps its own instructions in force", harness: "codex",
			own:     map[string]string{"AGENTS.md": "a", "AGENTS.override.md": "b"},
			account: map[string]string{"AGENTS.md": "c"}},
		{name: "nothing of your own", harness: "claude", own: map[string]string{"settings.json": `{"model": "opus"}`}, account: map[string]string{}},
		{name: "a filled account keeps its own", harness: "claude", own: map[string]string{"CLAUDE.md": "a"}, account: map[string]string{"CLAUDE.md": "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env, a := fillFixture(t, tc.harness, tc.own, tc.account)
			if got := Lacks(env, a); !slices.Equal(got, tc.lacks) {
				t.Errorf("lacks = %q, want %q", got, tc.lacks)
			}
			f, err := PlanFill(env, a)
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

func TestFillLeavesALinkedSkillsFolderAlone(t *testing.T) {
	t.Parallel()
	env, a := fillFixture(t, "claude", map[string]string{"skills/s/SKILL.md": "a"}, nil)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(a.Folder, "skills")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	f, err := PlanFill(env, a)
	if err != nil {
		t.Fatal(err)
	}
	if f.New() {
		t.Fatalf("plan = %+v", f)
	}
	if err := f.Apply(); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, elsewhere); len(got) != 0 {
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
