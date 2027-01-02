package cli_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/toon"
)

func TestAccountFillShowsThePlanAndWritesOnlyOnYes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	home, folder, side := t.TempDir(), t.TempDir(), t.TempDir()
	h.vars["HOME"] = home
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": folder, "side": side, "gone": filepath.Join(folder, "gone")}})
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
	write(filepath.Join(home, ".claude", "settings.json"), `{"env": {"TOKEN": "made-up-env-value"}, "model": "opus",
		"permissions": {"deny": ["Read(~/.claude/x)"]},
		"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "say \u001b]0;title\u0007 made-up-env-value \u202e"}]}]}}`)

	list := h.ok("account")
	has(t, "account", list, "accounts[3]{harness,name,folder,lacks,state}:", `"instructions, deny, hooks"`, "hand account fill HARNESS NAME")
	has(t, "account default", h.ok("account", "default", "claude", "work"), "claude (work) lacks instructions, deny, hooks of your own folder; `hand account fill claude work`")
	has(t, "account spare", h.ok("account", "spare", "claude", "side"), "claude (side) lacks instructions, deny, hooks")

	plan := h.ok("account", "fill", "claude", "work")
	has(t, "plan", plan, "status: planned", "instructions,CLAUDE.md,CLAUDE.md,new", "one line: @~/.claude/CLAUDE.md", "Stop", `\\x1b`, `\\u202e`, "env.TOKEN, model", "--yes")
	lacks(t, "plan", plan, "made-up-env-value", "\x1b", "\u202e", "\a")
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 0 {
		t.Fatalf("the plan wrote %v, %v", entries, err)
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		if err := os.Chmod(folder, 0o500); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := h.run("account", "fill", "claude", "work", "--yes")
		if err := os.Chmod(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		out := stdout + stderr
		has(t, "closed folder", out, "status: not filled", "nothing was made")
		lacks(t, "closed folder", out, "restart a running session")
		if code == 0 {
			t.Errorf("a fill that made nothing ended with 0")
		}
	}

	filled := h.ok("account", "fill", "claude", "work", "--yes")
	has(t, "fill", filled, "status: filled", "made", "restart a running session of claude (work)")
	lacks(t, "fill", filled, "made-up-env-value")
	b, err := os.ReadFile(filepath.Join(folder, "settings.json"))
	if err != nil || strings.Contains(string(b), "TOKEN") || !strings.Contains(string(b), "Stop") {
		t.Fatalf("settings = %s, %v", b, err)
	}
	has(t, "again", h.ok("account", "fill", "claude", "work", "--yes"), "status: nothing to add", "kept")
	has(t, "account after", h.ok("account"), "claude,work,"+toon.Value(folder)+`,"",`)
	lacks(t, "default after", h.ok("account", "default", "claude", "work"), "lacks")

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		write(filepath.Join(home, ".claude", "skills", "s", "SKILL.md"), "mine")
		closed := filepath.Join(side, "skills")
		if err := os.Mkdir(closed, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
		stdout, stderr, code := h.run("account", "fill", "claude", "side", "--yes")
		has(t, "closed skills folder", stdout+stderr, "status: partly filled", "the rest is done", "restart a running session of claude (side)")
		if code == 0 {
			t.Errorf("a fill that made only a part ended with 0")
		}
	}

	h.vars["HOME"] = t.TempDir()
	has(t, "nothing of your own", h.ok("account", "fill", "claude", "work"), "status: nothing to take")
	for name, want := range map[string]string{"default": "nothing to fill", "gone": "has no folder", "nobody": "has no account"} {
		stdout, stderr, code := h.run("account", "fill", "claude", name)
		if out := stdout + stderr; code == 0 || !strings.Contains(out, want) {
			t.Errorf("fill %s: %d %q%q, want %q", name, code, stdout, stderr, want)
		}
	}
}
