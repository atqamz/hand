package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, home, rel, body string) string {
	t.Helper()
	path := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func checked(t *testing.T, home string) []string {
	t.Helper()
	faults, err := Check(home, time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC), false)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range faults {
		out = append(out, f.Text)
	}
	return out
}

func TestCheckFindsWhatItCanProveAndNothingElse(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	home := filepath.Join(user, "fleet")
	const long = "Run the whole gate before a report says that it passed."
	for name, c := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"a passed date": {
			files: map[string]string{"memory/operator.md": "# Rules\n- Use the old gate (until 2027-01-01).\n- Use it today (until 2027-01-02).\n- And later (until 2027-03-31).\n- Not a date (until 2027-13-01).\n"},
			want:  []string{"memory/operator.md:2 ended on 2027-01-01"},
		},
		"a date that is only shown or quoted": {
			files: map[string]string{"memory/operator/a.md": "- Add its end, as `(until 2020-01-01)`.\n- The words were \"wait (until 2020-01-01)\" then.\n> (until 2020-01-01)\n\n```\n(until 2020-01-01)\n```\n~~~\n```\n(until 2020-01-01)\n```\n~~~\n- Show ``(until 2020-01-01)`` as syntax.\n"},
		},
		"files over their limits": {
			files: map[string]string{
				"memory/operator.md":            strings.Repeat("x", 9000),
				"memory/operator/at.md":         strings.Repeat("x", TopicLimit),
				"memory/operator/over.md":       strings.Repeat("x", TopicLimit+1),
				"memory/projects/at.md":         strings.Repeat("y", ProjectLimit),
				"memory/projects/over.md":       strings.Repeat("y", ProjectLimit+1),
				"memory/archive/rules.md":       strings.Repeat("z", 50000),
				"memory/operator/not-notes.txt": strings.Repeat("z", 50000),
			},
			want: []string{"memory/operator/over.md is 8001 bytes, limit 8000", "memory/projects/over.md is 12001 bytes, limit 12000"},
		},
		"a path that is gone": {
			files: map[string]string{
				"reports/t1/here.md": "x",
				"memory/projects/p.md": "## Notes\n- See `reports/t1/here.md:12-14`, `reports/t1/`, `projects/p.md` and `memory/projects/p.md`.\n" +
					"  The old one was `reports/t2/gone.md:3,9`.\n- Also `~/fleet/reports/t3/gone.md` and `" + filepath.ToSlash(home) + "/reports/t1/here.md`.\n",
			},
			want: []string{"memory/projects/p.md:3 names `reports/t2/gone.md:3,9`, which does not exist", "memory/projects/p.md:4 names `~/fleet/reports/t3/gone.md`, which does not exist"},
		},
		"a path that proves nothing": {
			files: map[string]string{
				"reports/t1/here.md": "x",
				"memory/operator/a.md": "- Placeholders: `reports/tN/brief.md`, `reports/<task>/x.md`, `memory/operator/NAME.md`, `reports/t1/{a,b}.md`, `reports/*/x.md`, `reports/…/x.md`, `reports/tNNNN/x.md`.\n" +
					"- Other machines: `/var/lib/app/backups/t2`, `~/elsewhere/x.md`, `build:/srv/app`, `https://example.org/reports/x`.\n" +
					"- Quoted: \"write it to `reports/t9/gone.md`\" and “`reports/t9/gone.md`”.\n" +
					"> `reports/t9/gone.md`\n" +
					"- A repository's own: `internal/board`, `docs/api.md`, and a folder this fleet never had: `shots/t1/a.png`.\n" +
					"- Dots: `reports/t7/...` and `reports/t1/here.md.`.\n" +
					"- A command: `cat reports/t9/gone.md`, an unquoted reports/t9/gone.md.\n\n```\n`reports/t9/gone.md`\n```\n",
			},
		},
		"a rule that stands twice": {
			files: map[string]string{
				"memory/operator/a.md": "- " + long + "\n- Short one.\n",
				"memory/projects/p.md": "- " + long + "\n- Short one.\n- A rule that differs from every other one here.\n",
			},
			want: []string{"memory/projects/p.md:1 is the same rule as memory/operator/a.md:1"},
		},
		"a core line that its topic also holds": {
			files: map[string]string{"memory/operator.md": "- " + long + "\n", "memory/operator/a.md": "- " + long + "\n"},
		},
		"bullets that differ only in spacing": {
			files: map[string]string{"memory/operator/a.md": "- " + long + " Answer `A  B`.\n- " + long + " Answer `A B`.\n"},
		},
		"a path between two backticks": {
			files: map[string]string{"memory/operator/a.md": "- See ``memory/gone.md``.\n"},
			want:  []string{"memory/operator/a.md:1 names `memory/gone.md`, which does not exist"},
		},
		"bullets that differ only further down": {
			files: map[string]string{"memory/operator/a.md": "- " + long + "\n  Only for the first.\n- " + long + "\n  Only for the second.\n"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, dir := range []string{"memory", "reports"} {
				if err := os.RemoveAll(filepath.Join(home, dir)); err != nil {
					t.Fatal(err)
				}
			}
			for rel, body := range c.files {
				write(t, home, rel, body)
			}
			if got := checked(t, home); !slices.Equal(got, c.want) {
				t.Fatalf("faults = %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheQuickCheckCountsOnlyPathsAgainstItsBound(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	var body strings.Builder
	for i := range quickPaths + 1 {
		fmt.Fprintf(&body, "- Run `step %d` with `--flag-%d`.\n", i, i)
	}
	body.WriteString("- See `memory/gone.md`.\n")
	write(t, home, "memory/operator.md", body.String())
	faults, err := Check(home, time.Now(), true)
	if err != nil || len(faults) != 1 || faults[0].Kind != Gone {
		t.Fatalf("faults = %+v, %v", faults, err)
	}
}

func TestAFleetWithoutMemoryHasNothingToShow(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if got := checked(t, home); len(got) != 0 {
		t.Fatalf("faults = %q", got)
	}
	if c, err := Leftovers(home); err != nil || c != (Clutter{}) {
		t.Fatalf("leftovers = %+v, %v", c, err)
	}
	if err := ArchiveHandoff(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "memory")); !os.IsNotExist(err) {
		t.Fatalf("a memory folder appeared: %v", err)
	}
}

func TestLeftoversCountPicturesAndOldHandoffs(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		files []string
		tied  bool
		want  Clutter
	}{
		"of two notes of one time handoff.md is current": {files: []string{"memory/handoff-s1.md", "memory/handoff.md"}, tied: true, want: Clutter{Handoffs: 1}},
		"the current note is not old":                    {files: []string{"memory/handoff-s1.md", "memory/handoff-s2.md", "memory/handoff.md"}, want: Clutter{Handoffs: 2}},
		"a hand-written current note":                    {files: []string{"memory/handoff.md", "memory/handoff-s1.md", "memory/handoff-s2.md"}, want: Clutter{Handoffs: 1}},
		"archived copies are in place":                   {files: []string{"memory/archive/handoffs/handoff-s1.md", "memory/handoff.md"}, want: Clutter{}},
		"pictures at any depth":                          {files: []string{"memory/shots/a.PNG", "memory/archive/b.mp4", "memory/c.txt"}, want: Clutter{Pictures: 2, PictureBytes: 2}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			for i, rel := range c.files {
				path := write(t, home, rel, "x")
				at := time.Date(2026, 12, 1, 0, i, 0, 0, time.UTC)
				if c.tied {
					at = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
				}
				if err := os.Chtimes(path, at, at); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := Leftovers(home); err != nil || got != c.want {
				t.Fatalf("leftovers = %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}

func TestArchiveHandoffKeepsEveryOldNoteOnce(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	at := time.Date(2026, 11, 1, 10, 0, 5, 0, time.UTC)
	note := func(body string, mod time.Time) {
		t.Helper()
		path := write(t, home, "memory/handoff.md", body)
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
		if err := ArchiveHandoff(home); err != nil {
			t.Fatal(err)
		}
	}
	note("", at)
	note("first", at)
	note("first", at)
	note("second", at)
	note("third", at.Add(20*time.Second))
	got := map[string]string{}
	dir := filepath.Join(home, filepath.FromSlash(HandoffArchive))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		got[e.Name()] = string(b)
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.ModTime().Sub(at) > time.Minute {
			t.Errorf("%s is dated %s, not as the note it copies", e.Name(), info.ModTime())
		}
	}
	want := map[string]string{"handoff-20261101T100005Z.md": "first", "handoff-20261101T100005Z-2.md": "second", "handoff-20261101T100025Z.md": "third"}
	if len(got) != len(want) {
		t.Fatalf("archive = %v, want %v", got, want)
	}
	for name, body := range want {
		if got[name] != body {
			t.Fatalf("archive = %v, want %v", got, want)
		}
	}
}
