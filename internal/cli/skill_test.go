package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/skills"
)

func TestInitInstallsTheBootstrapAndTheSkill(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.name = "hand-next"
	h.ok("init")
	want := strings.NewReplacer("`hand ", "`hand-next ", "`hand`", "`hand-next`").Replace(skills.Bootstrap)
	if b, err := os.ReadFile(filepath.Join(h.home, "AGENTS.md")); err != nil || string(b) != want {
		t.Fatalf("AGENTS.md is not the embedded bootstrap: %v\n%s", err, b)
	}
	for _, rel := range []string{".claude/skills/secondhand/SKILL.md", ".agents/skills/secondhand/references/mcp.md"} {
		if b, err := os.ReadFile(filepath.Join(h.home, filepath.FromSlash(rel))); err != nil || len(b) == 0 {
			t.Fatalf("%s: %d bytes, %v", rel, len(b), err)
		}
	}
	if _, _, code := h.run("skill"); code != 2 {
		t.Fatalf("hand skill still exists: code %d", code)
	}
}

func TestInitInstallsTheCleanupSkill(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	for _, root := range []string{".claude", ".agents", ".grok", ".pi"} {
		skill, err := os.ReadFile(filepath.Join(h.home, root, "skills", "secondhand-cleanup", "SKILL.md"))
		if err != nil || !strings.HasPrefix(string(skill), "---\nname: secondhand-cleanup\n") {
			t.Fatalf("%s: skill = %q, %v", root, skill, err)
		}
		for _, want := range []string{"`hand gc --older-than 30d`", "`hand gc --older-than 30d --yes reports/t12 shots/t12`", "`hand decision ask tN", "the total size and the options", "`hand orient`", "Never run `rm`", "`hand task add --goal", "Never delete a file that a live task, an open decision or a delivered file points to", "freed size"} {
			if !strings.Contains(string(skill), want) {
				t.Fatalf("%s: cleanup skill missing %q", root, want)
			}
		}
	}
	if out := h.ok("orient"); strings.Contains(out, "artifacts") {
		t.Fatalf("a fresh fleet warns: %s", out)
	}
	old := filepath.Join(h.home, "reports", "t1", "a.md")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-40 * day)
	if err := os.Chtimes(old, when, when); err != nil {
		t.Fatal(err)
	}
	if out := h.ok("orient"); !strings.Contains(out, "artifacts: 1 file is older than 30d") || !strings.Contains(out, "`secondhand-cleanup` skill") {
		t.Fatalf("orient does not warn:\n%s", out)
	}
}

func TestInitNextToAForeignAgentsFileWritesNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.home, "AGENTS.md"), []byte("# my repo rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("init"); code != 3 || !strings.Contains(errOut, "AGENTS.md is not Hand's") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	for _, name := range []string{"hand.db", "CLAUDE.md", "memory", "routing.json"} {
		if _, err := os.Stat(filepath.Join(h.home, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("refused init still wrote %s: %v", name, err)
		}
	}
}

func TestInstalledTextsNameOnlyRealCommandsAndFlags(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	texts, err := filepath.Glob(filepath.Join(h.home, ".claude", "skills", "secondhand*", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	references, err := filepath.Glob(filepath.Join(h.home, ".claude", "skills", "secondhand*", "references", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	span := regexp.MustCompile("`hand ([^`]+)`")
	word := regexp.MustCompile(`^[a-z][a-z-]*$`)
	flag := regexp.MustCompile(`(?:^|[\s\[])--([a-z][a-z-]*)`)
	help := map[string]string{}
	seen := 0
	for _, path := range append(append(texts, references...), filepath.Join(h.home, "AGENTS.md")) {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range span.FindAllStringSubmatch(string(b), -1) {
			var args []string
			for _, w := range strings.Fields(m[1]) {
				if len(args) == 3 || !word.MatchString(w) {
					break
				}
				args = append(args, w)
			}
			if len(args) == 0 {
				continue
			}
			seen++
			key := strings.Join(args, " ")
			if _, ok := help[key]; !ok {
				out, errOut, _ := h.run(append(args, "--help")...)
				help[key] = out + errOut
			}
			if strings.HasPrefix(help[key], "error: ") {
				t.Errorf("%s names `hand %s`, which does not exist: %s", filepath.Base(path), key, help[key])
				continue
			}
			for _, f := range flag.FindAllStringSubmatch(m[1], -1) {
				if f[1] != "home" && !strings.Contains(help[key], "\n  -"+f[1]+"\n") && !strings.Contains(help[key], "\n  -"+f[1]+" ") {
					t.Errorf("%s names `hand %s --%s`, which does not exist", filepath.Base(path), key, f[1])
				}
			}
		}
	}
	if seen < 60 {
		t.Fatalf("found only %d commands", seen)
	}
}

func TestInitBesideA07FleetRefusesInOneLine(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for rel, body := range map[string]string{"state/hand.db": "0.7", "data/operator.md": "# Operator\n"} {
		path := filepath.Join(h.home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, errOut, code := h.run("init")
	if code != 3 || out != "" || strings.Count(strings.TrimSpace(errOut), "\n") != 0 || !strings.Contains(errOut, h.home+" holds Hand 0.7 data") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	for _, name := range []string{"hand.db", "AGENTS.md", "CLAUDE.md", "memory", "routing.json", ".claude"} {
		if _, err := os.Stat(filepath.Join(h.home, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("refused init still wrote %s: %v", name, err)
		}
	}
}

func TestInitKeepsAnExistingFleetThatStillHasA07File(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	marker := filepath.Join(h.home, "state", "hand.db")
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("0.7"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := h.run("init"); code != 0 || !strings.Contains(out, "created: false") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "0.7" {
		t.Fatalf("marker = %q, %v", b, err)
	}
	h.ok("task", "list")
}
