package state

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func reusableTask(t *testing.T, s *Store, project, title, body string) Task {
	t.Helper()
	ctx := context.Background()
	task, err := s.AddTask(ctx, project, title, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTaskReport(ctx, task.ID, ReportProgress, body); err != nil {
		t.Fatal(err)
	}
	return task
}

func reusableSetup(t *testing.T, project, repo string) *Store {
	t.Helper()
	home := t.TempDir()
	s, err := Open(filepath.Join(home, "hand.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.AddProject(context.Background(), project, repo, ""); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestReusableParsesTheGrammar(t *testing.T) {
	t.Parallel()
	valid := []struct{ line, path, usage string }{
		{"Reusable: /home/atqa/proj/scripts/shots.sh — screenshot the board at 1280 wide", "/home/atqa/proj/scripts/shots.sh", "screenshot the board at 1280 wide"},
		{"Reusable: /home/atqa/fleet/scripts/ci.sh - print the failing job once checks end", "/home/atqa/fleet/scripts/ci.sh", "print the failing job once checks end"},
		{`Reusable: ` + "`/home/atqa/proj/scripts/x.sh`" + ` — backticked, usage with "—" inside is fine`, "/home/atqa/proj/scripts/x.sh", `backticked, usage with "—" inside is fine`},
		{"Reusable: `" + "/a/check - local.sh" + "` — smoke", "/a/check - local.sh", "smoke"},
		{"Reusable: /a/b.sh — run\u0085it", "/a/b.sh", "runit"},
		{"Reusable: /home/atqa/proj/scripts/two words.sh — path with spaces", "/home/atqa/proj/scripts/two words.sh", "path with spaces"},
		{"- Reusable: /home/atqa/proj/scripts/bullet.sh — bullet", "/home/atqa/proj/scripts/bullet.sh", "bullet"},
		{"  * Reusable: /a/b.sh — indented", "/a/b.sh", "indented"},
		{`Reusable: C:\proj\x.sh — windows`, `C:\proj\x.sh`, "windows"},
		{"Reusable: C:/proj/x.sh — forward", "C:/proj/x.sh", "forward"},
		{`Reusable: \\host\share\x.sh — unc`, `\\host\share\x.sh`, "unc"},
		{"Reusable: /a/b.sh", "/a/b.sh", ""},
		{"Reusable: /a/b.sh — run\x01 `it", "/a/b.sh", "run it"},
	}
	for _, tc := range valid {
		got := parseReusable("Prose before.\n" + tc.line + "\nProse after.")
		if len(got) != 1 || got[0].Path != tc.path || got[0].Usage != tc.usage {
			t.Errorf("parseReusable(%q) = %+v, want path %q usage %q", tc.line, got, tc.path, tc.usage)
		}
	}
	dropped := []string{
		"Reusable: scripts/x.sh — build",
		"Reusable: ~/proj/x.sh — home",
		"Reusable: $HOME/x.sh — variable",
		"Reusable: None",
		"Reusable: none.",
		"Reusable: n/a",
		"Reusable: /a/`x`.sh — backtick in the path",
		"Reusable:",
		"reusable: /a/b.sh — lowercase",
		"Reusable: /a/\x00b.sh — control character in the path",
		"Reusable: /a/\u0085b.sh — unicode control character in the path",
	}
	for _, line := range dropped {
		if got := parseReusable(line); len(got) != 0 {
			t.Errorf("parseReusable(%q) = %+v, want no entry", line, got)
		}
	}
	if got := parseReusable("Reusable: none"); len(got) != 0 {
		t.Errorf("none = %+v, want no entry", got)
	}
	if got := parseReusable("A sentence that mentions Reusable: /a/b.sh inline."); len(got) != 0 {
		t.Errorf("inline mention = %+v, want no entry", got)
	}
	long := "Reusable: /a/b.sh — " + strings.Repeat("a", 200)
	got := parseReusable(long)
	if len(got) != 1 || len(got[0].Usage) != 160 || !strings.HasSuffix(got[0].Usage, "…") {
		t.Fatalf("long usage = %+v (len %d), want 160 bytes ending in …", got, len(got[0].Usage))
	}
}

func TestReusableNewestWinsPerPath(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	now := fixed
	s, err := Open(filepath.Join(home, "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	repo := filepath.Join(home, "app")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(repo, "scripts", "shots.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddProject(ctx, "app", repo, ""); err != nil {
		t.Fatal(err)
	}
	first := reusableTask(t, s, "app", "First", "Reusable: "+script+" — first")
	now = now.Add(time.Minute)
	second := reusableTask(t, s, "app", "Second", "Reusable: "+script+" — second")
	entries, err := s.ProjectScripts(ctx, "app")
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if e := entries[0]; e.Usage != "second" || e.TaskID != second.ID || e.State != ScriptFile {
		t.Fatalf("newest entry = %+v, want the second report", e)
	}
	if e := entries[0]; e.ReportID <= 0 || e.At == "" || e.Project != "app" {
		t.Fatalf("entry fields = %+v", e)
	}
	if _, err := s.db.Exec(`UPDATE report SET created_at = 'not a time' WHERE id = ?`, entries[0].ReportID); err != nil {
		t.Fatal(err)
	}
	entries, err = s.ProjectScripts(ctx, "app")
	if err != nil || len(entries) != 1 || entries[0].Usage != "first" || entries[0].TaskID != first.ID {
		t.Fatalf("unparsable newest = %+v, %v, want the first report", entries, err)
	}
	other := filepath.Join(repo, "scripts", "other.sh")
	if err := os.WriteFile(other, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	third := reusableTask(t, s, "app", "Third", "Reusable: "+other+" — third")
	fourth := reusableTask(t, s, "app", "Fourth", "Reusable: "+other+" — fourth")
	if third.ID == fourth.ID {
		t.Fatal("tasks share an id")
	}
	entries, err = s.ProjectScripts(ctx, "app")
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	for _, e := range entries {
		if e.Path == other && (e.Usage != "fourth" || e.TaskID != fourth.ID) {
			t.Fatalf("same-time entry = %+v, want the larger report id", e)
		}
	}
	if _, err := s.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	read := reusableTask(t, s, "app", "Read", "Nothing to reuse.")
	if _, err := s.Transition(ctx, read.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	readerReport(t, s, read.ID, "Reusable: "+other+" — reader\n> Reusable: "+other+" — quoted")
	after, err := s.ProjectScripts(ctx, "app")
	if err != nil || !slices.Equal(after, entries) {
		t.Fatalf("after a reader's report = %+v, %v, want %+v", after, err, entries)
	}
}

func TestReusableNoneIsNotAnEntry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := t.TempDir()
	s := reusableSetup(t, "app", repo)
	reusableTask(t, s, "app", "Nothing", "Reusable: none")
	if entries, err := s.ProjectScripts(ctx, "app"); err != nil || len(entries) != 0 {
		t.Fatalf("entries after none = %+v, %v", entries, err)
	}
	script := filepath.Join(repo, "x.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	reusableTask(t, s, "app", "Named", "Reusable: "+script+" — named")
	reusableTask(t, s, "app", "None later", "Reusable: none")
	entries, err := s.ProjectScripts(ctx, "app")
	if err != nil || len(entries) != 1 || entries[0].Path != script {
		t.Fatalf("entries = %+v, %v, want the earlier script", entries, err)
	}
}

func TestReusableAttributesToTheReportingProject(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home := t.TempDir()
	s, err := Open(filepath.Join(home, "hand.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	appRepo := filepath.Join(t.TempDir(), "app")
	otherRepo := filepath.Join(t.TempDir(), "other")
	for _, repo := range []string{appRepo, otherRepo} {
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []struct{ name, repo string }{{"app", appRepo}, {"other", otherRepo}} {
		if _, err := s.AddProject(ctx, p.name, p.repo, ""); err != nil {
			t.Fatal(err)
		}
	}
	foreign := filepath.Join(otherRepo, "x.sh")
	if err := os.WriteFile(foreign, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(home, "scripts", "shared.sh")
	if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shared, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	reusableTask(t, s, "app", "Foreign", "Reusable: "+foreign+" — another project\nReusable: "+shared+" — shared")
	entries, err := s.ProjectScripts(ctx, "app")
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	for _, e := range entries {
		if e.Project != "app" {
			t.Errorf("%s filed under %q, want app", e.Path, e.Project)
		}
		switch e.Path {
		case foreign:
			if e.State != ScriptOutside {
				t.Errorf("foreign path state = %q, want outside", e.State)
			}
		case shared:
			if e.State != ScriptFile {
				t.Errorf("fleet home path state = %q, want file", e.State)
			}
		}
	}
	if entries, err := s.ProjectScripts(ctx, "other"); err != nil || len(entries) != 0 {
		t.Fatalf("other entries = %+v, %v", entries, err)
	}
}

func TestReusableClassifiesWorktreeOutsideMissingFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home := t.TempDir()
	s, err := Open(filepath.Join(home, "hand.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddProject(ctx, "app", repo, ""); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(repo, "scripts", "shots.sh")
	if err := os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(repo, "scripts", "gone.sh")
	dir := filepath.Join(repo, "scripts")
	outside := filepath.Join(t.TempDir(), "elsewhere.sh")
	worktree := filepath.Join(home, "worktrees", "fab28ae721878", "t3-a4", "scripts", "x.sh")
	body := strings.Join([]string{
		"Reusable: " + file + " — file",
		"Reusable: " + absent + " — absent",
		"Reusable: " + dir + " — directory",
		"Reusable: " + outside + " — outside",
		"Reusable: " + worktree + " — worktree",
	}, "\n")
	reusableTask(t, s, "app", "States", body)
	entries, err := s.ProjectScripts(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{file: ScriptFile, absent: ScriptMissing, dir: ScriptMissing, outside: ScriptOutside, worktree: ScriptWorktree}
	for _, e := range entries {
		if state, ok := want[e.Path]; ok && e.State != state {
			t.Errorf("%s state = %q, want %q", e.Path, e.State, state)
		}
	}
	if len(entries) != len(want) {
		t.Fatalf("entries = %d, want %d: %+v", len(entries), len(want), entries)
	}
	for _, e := range entries {
		if e.Path == worktree && e.State != ScriptWorktree {
			t.Errorf("fleet worktree state = %q", e.State)
		}
	}
	if runtime.GOOS != "windows" {
		target := filepath.Join(t.TempDir(), "target.sh")
		if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(repo, "scripts", "link.sh")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		reusableTask(t, s, "app", "Link", "Reusable: "+link+" — link outside")
		entries, err := s.ProjectScripts(ctx, "app")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Path == link && e.State != ScriptMissing {
				t.Errorf("symlink resolving outside state = %q, want missing", e.State)
			}
		}
	}
}

func TestReusableParsesAHeadingList(t *testing.T) {
	t.Parallel()
	body := strings.Join([]string{
		"Done.",
		"",
		"## Reusable",
		"- /a/one.sh — first",
		"- /a/two words.sh - second",
		"",
		"## Notes",
		"- /a/not.sh — not an entry",
	}, "\n")
	got := parseReusable(body)
	want := []reusableRef{
		{Path: "/a/one.sh", Usage: "first"},
		{Path: "/a/two words.sh", Usage: "second"},
	}
	if len(got) != len(want) {
		t.Fatalf("parseReusable = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if inline := parseReusable("Reusable: /a/inline.sh — inline"); len(inline) != 1 || inline[0].Path != "/a/inline.sh" {
		t.Errorf("inline form = %+v", inline)
	}
}

func TestReusableResolvesASymlinkedProject(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs a privilege Windows CI does not grant")
	}
	ctx := context.Background()
	home := t.TempDir()
	s, err := Open(filepath.Join(home, "hand.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link-repo")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddProject(ctx, "app", link, ""); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(real, "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	reusableTask(t, s, "app", "Real", "Reusable: "+script+" — real path under a linked project")
	entries, err := s.ProjectScripts(ctx, "app")
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if entries[0].State != ScriptFile {
		t.Fatalf("state = %q, want file", entries[0].State)
	}
}

func TestReusableKeepsAReposWorktreeShapedFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := t.TempDir()
	s := reusableSetup(t, "app", repo)
	script := filepath.Join(repo, "fixtures", "worktrees", "t9-a9", "run.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	reusableTask(t, s, "app", "Fixture", "Reusable: "+script+" — a repo fixture")
	entries, err := s.ProjectScripts(ctx, "app")
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if entries[0].State != ScriptFile {
		t.Fatalf("state = %q, want file", entries[0].State)
	}
}

func TestReusableCleansForeignPathsByTheirOwnSyntax(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("drive paths are native on Windows; this rule keeps a foreign one absolute elsewhere")
	}
	for _, tc := range []struct{ in, want string }{
		{"C:/../x.sh", "C:/x.sh"},
		{`C:\repo\scripts\..\x.sh`, "C:/repo/x.sh"},
		{`\\host\share\..\x.sh`, `\\host\share\..\x.sh`},
	} {
		if got := cleanScriptPath(tc.in); got != tc.want {
			t.Errorf("cleanScriptPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestReusableFindsAHeadingOnlyReport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := t.TempDir()
	s := reusableSetup(t, "app", repo)
	script := filepath.Join(repo, "check.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	reusableTask(t, s, "app", "Heading", "## Reusable\n- "+script+" — run checks")
	entries, err := s.ProjectScripts(ctx, "app")
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if entries[0].Path != script || entries[0].State != ScriptFile {
		t.Fatalf("entry = %+v", entries[0])
	}
}
