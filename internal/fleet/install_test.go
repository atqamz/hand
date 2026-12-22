package fleet_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/skills"
)

var skillPaths = []string{".claude/skills/secondhand/SKILL.md", ".agents/skills/secondhand/SKILL.md", ".grok/skills/secondhand/SKILL.md", ".pi/skills/secondhand/SKILL.md"}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallWritesTheBootstrapAndTheSkill(t *testing.T) {
	home := t.TempDir()
	for range 2 {
		if err := fleet.Install(home, "hand"); err != nil {
			t.Fatal(err)
		}
		if got := read(t, filepath.Join(home, "AGENTS.md")); got != skills.Bootstrap {
			t.Fatalf("AGENTS.md = %q", got)
		}
		if got := read(t, filepath.Join(home, "CLAUDE.md")); got != "@AGENTS.md\n" {
			t.Fatalf("CLAUDE.md = %q", got)
		}
		for _, root := range fleet.SkillRoots {
			for rel, body := range skills.Files() {
				p := filepath.Join(root, "skills", filepath.FromSlash(rel))
				if got := read(t, filepath.Join(home, p)); got != body {
					t.Fatalf("%s differs from the embedded file", p)
				}
			}
		}
	}
}

func TestInstallRewritesEmptyFiles(t *testing.T) {
	home := t.TempDir()
	want := map[string]string{"AGENTS.md": skills.Bootstrap, "CLAUDE.md": "@AGENTS.md\n"}
	for _, root := range fleet.SkillRoots {
		for rel, body := range skills.Files() {
			want[filepath.Join(root, "skills", filepath.FromSlash(rel))] = body
		}
	}
	for rel := range want {
		write(t, filepath.Join(home, rel), "")
	}
	if err := fleet.Install(home, "hand"); err != nil {
		t.Fatal(err)
	}
	for rel, body := range want {
		if read(t, filepath.Join(home, rel)) != body {
			t.Fatalf("%s was not written again", rel)
		}
	}
}

func TestInstallReplacesTheOldFleetBootstrap(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, "AGENTS.md"), "## Secondhand supervisor bootstrap\n\nold rules\n")
	write(t, filepath.Join(home, "CLAUDE.md"), "@AGENTS.md")
	write(t, filepath.Join(home, skillPaths[0]), "---\nname: secondhand\nmetadata:\n  source: atqamz/hand\n  managed-by: hand\n---\nold skill\n")
	if err := fleet.Install(home, "hand"); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(home, "AGENTS.md")) != skills.Bootstrap || read(t, filepath.Join(home, skillPaths[0])) != skills.Secondhand {
		t.Fatal("old Hand files were not replaced")
	}
}

func TestInstallThatFailsHalfwayKeepsTheOldSkill(t *testing.T) {
	home := t.TempDir()
	old := "---\nname: secondhand\nmetadata:\n  managed-by: hand\n---\nold skill\n"
	for _, p := range skillPaths {
		write(t, filepath.Join(home, p), old)
	}
	unwritable := filepath.Join(home, ".claude/skills/secondhand/references/mcp.md")
	write(t, filepath.Join(filepath.Dir(unwritable), "waiting.md"), skills.ReferenceMarker+"\n")
	if err := os.Symlink(filepath.Join("missing", "mcp.md"), unwritable); err != nil {
		t.Fatal(err)
	}
	if err := fleet.Install(home, "hand"); err == nil {
		t.Fatal("install wrote through a link into a missing folder")
	}
	for _, p := range skillPaths {
		if got := read(t, filepath.Join(home, p)); got != old {
			t.Fatalf("%s was replaced before every file it names was written", p)
		}
	}
}

func TestInstallRefusesForeignFilesAndWritesNothing(t *testing.T) {
	reference := ".agents/skills/secondhand/references/mcp.md"
	cases := []struct{ rel, body string }{
		{"AGENTS.md", "mine\n"},
		{"CLAUDE.md", "mine\n"},
		{skillPaths[1], "mine\n"},
		{reference, "mine\n"},
		{reference, "metadata:\n  managed-by: hand\n"},
		{"AGENTS.md", "x"},
		{"CLAUDE.md", "x"},
		{skillPaths[1], "x"},
		{reference, "x"},
	}
	marker, _, _ := strings.Cut(skills.Bootstrap, "\n")
	for _, near := range []struct{ rel, marker string }{{"AGENTS.md", marker}, {"AGENTS.md", "## Secondhand supervisor bootstrap"}, {"CLAUDE.md", "@AGENTS.md"}} {
		for i := range near.marker {
			for _, body := range []string{near.marker[:i] + "?" + near.marker[i+1:] + "\nmine\r\n", "mine\n" + near.marker[i:] + "\n"} {
				cases = append(cases, struct{ rel, body string }{near.rel, body})
			}
		}
	}
	for _, tc := range cases {
		rel := tc.rel
		home := t.TempDir()
		write(t, filepath.Join(home, rel), tc.body)
		err := fleet.Install(home, "hand")
		if !errors.Is(err, state.ErrConflict) || !strings.Contains(err.Error(), filepath.FromSlash(rel)) {
			t.Fatalf("%s: install = %v", rel, err)
		}
		if read(t, filepath.Join(home, rel)) != tc.body {
			t.Fatalf("%s was overwritten", rel)
		}
		entries, _ := os.ReadDir(home)
		if len(entries) != 1 {
			t.Fatalf("%s: install wrote %d entries, want only the foreign file", rel, len(entries))
		}
	}
}

func TestInstallNeverWritesOutsideTheHome(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	if err := fleet.Install(home, "hand"); err == nil {
		t.Fatal("install followed a symlink out of the home")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("install wrote %d entries outside the home", len(entries))
	}
}

func TestInstallLeavesAnEmptyFileBehindALinkOutOfTheHome(t *testing.T) {
	for _, rel := range []string{"AGENTS.md", "CLAUDE.md", skillPaths[0], ".agents/skills/secondhand/references/mcp.md"} {
		home, outside := t.TempDir(), filepath.Join(t.TempDir(), "empty")
		write(t, outside, "")
		link := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		target, err := filepath.Rel(filepath.Dir(link), outside)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if err := fleet.Install(home, "hand"); err == nil {
			t.Fatalf("%s: install followed a link out of the home", rel)
		}
		if got := read(t, outside); got != "" {
			t.Fatalf("%s: install wrote %d bytes outside the home", rel, len(got))
		}
	}
}

func TestInstallSpeaksTheCommandName(t *testing.T) {
	home := t.TempDir()
	if err := fleet.Install(home, "hand-next"); err != nil {
		t.Fatal(err)
	}
	agents := read(t, filepath.Join(home, "AGENTS.md"))
	skill := read(t, filepath.Join(home, skillPaths[0]))
	reference := read(t, filepath.Join(home, ".claude/skills/secondhand/references/waiting.md"))
	for name, text := range map[string]string{"AGENTS.md": agents, "SKILL.md": skill, "waiting.md": reference} {
		if !strings.Contains(text, "`hand-next orient`") || strings.Contains(text, "`hand ") || strings.Contains(text, "`hand`") {
			t.Fatalf("%s does not name hand-next throughout:\n%s", name, text)
		}
	}
	if err := fleet.Install(home, "hand"); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(home, "AGENTS.md")) != skills.Bootstrap {
		t.Fatal("a later init under the plain name did not restore the plain bootstrap")
	}
}

func TestADirectoryIsNotThe07Marker(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "state", "hand.db"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fleet.RefuseBeside07(home); err != nil {
		t.Fatal(err)
	}
}

func TestARegular07MarkerIsRefused(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, "state", "hand.db"), "0.7")
	err := fleet.RefuseBeside07(home)
	if !errors.Is(err, state.ErrConflict) || !strings.Contains(err.Error(), "holds Hand 0.7 data") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("refuse = %v", err)
	}
}

func TestAnUnreadable07MarkerIsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any folder")
	}
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes: Windows has no unreadable folder")
	}
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(home, "state"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(home, "state"), 0o755) })
	if err := fleet.RefuseBeside07(home); err == nil || !strings.Contains(err.Error(), "check for Hand 0.7 data") {
		t.Fatalf("refuse = %v", err)
	}
}
