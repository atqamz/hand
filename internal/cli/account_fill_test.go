package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/toon"
)

func TestAccountFillShowsThePlanAndWritesOnlyOnYes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	home, folder := t.TempDir(), t.TempDir()
	h.vars["HOME"] = home
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": folder, "side": t.TempDir(), "gone": filepath.Join(folder, "gone")}})
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".claude", "CLAUDE.md"), "mine")
	write(filepath.Join(home, ".claude", "skills", "review", "SKILL.md"), "mine")

	list := h.ok("account")
	has(t, "account", list, "accounts[3]{harness,name,folder,lacks,state}:", `"instructions, skills"`, "hand account fill HARNESS NAME")
	has(t, "account default", h.ok("account", "default", "claude", "work"), "claude (work) lacks instructions, skills of your own folder; `hand account fill claude work`")
	has(t, "account spare", h.ok("account", "spare", "claude", "side"), "claude (side) lacks instructions, skills")

	plan := h.ok("account", "fill", "claude", "work")
	has(t, "plan", plan, "status: planned", "instructions,CLAUDE.md,CLAUDE.md,new", "--yes")
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 0 {
		t.Fatalf("the plan wrote %v, %v", entries, err)
	}

	filled := h.ok("account", "fill", "claude", "work", "--yes")
	has(t, "fill", filled, "status: filled", "made", "restart a running session of claude (work)")
	if b, err := os.ReadFile(filepath.Join(folder, "CLAUDE.md")); err != nil || string(b) != "@~/.claude/CLAUDE.md\n" {
		t.Fatalf("CLAUDE.md = %q, %v", b, err)
	}
	has(t, "again", h.ok("account", "fill", "claude", "work", "--yes"), "status: nothing to add", "kept")
	has(t, "account after", h.ok("account"), "claude,work,"+toon.Value(folder)+`,"",`)
	lacks(t, "default after", h.ok("account", "default", "claude", "work"), "lacks")

	h.vars["HOME"] = t.TempDir()
	has(t, "nothing of your own", h.ok("account", "fill", "claude", "work"), "status: nothing to take")
	for name, want := range map[string]string{"default": "nothing to fill", "gone": "has no folder", "nobody": "has no account"} {
		stdout, stderr, code := h.run("account", "fill", "claude", name)
		if out := stdout + stderr; code == 0 || !strings.Contains(out, want) {
			t.Errorf("fill %s: %d %q%q, want %q", name, code, stdout, stderr, want)
		}
	}
}
