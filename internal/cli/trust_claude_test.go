package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func claudeScreen(t *testing.T, name string, paths ...string) (no, yes string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "harness", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	head, rest, ok := strings.Cut(string(b), "?\n\n")
	_, foot, cut := strings.Cut(rest, "\n\n")
	if !ok || !cut {
		t.Fatalf("%s has another layout:\n%s", name, b)
	}
	no = head + "?\n\n " + strings.Join(paths, "\n ") + "\n\n" + foot
	yes = strings.NewReplacer("❯ No", "  No", "  Yes", "❯ Yes").Replace(no)
	if !strings.Contains(no, "❯ No, exit") || !strings.Contains(yes, "❯ Yes, I trust this ") {
		t.Fatalf("%s has other rows:\n%s", name, b)
	}
	return no, yes
}

const (
	claudeFolder     = "claude-2.1.355-trust.txt"
	claudeRepository = "claude-2.1.355-trust-repository.txt"
)

func TestClaudeNewTrustScreensAreAcceptedForTheirOwnFolderAndRepository(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		file, worktree, repo string
		shown                []string
	}{
		"folder":     {claudeFolder, "/home/me/fleet", "", []string{"/home/me/fleet"}},
		"repository": {claudeRepository, "/home/me/wt/t1-a1", "/home/me/app", []string{"/home/me/app", "Opened from /home/me/wt/t1-a1"}},
		"windows":    {claudeRepository, `D:\a\wt\t1-a1`, `D:\a\app`, []string{"D:/a/app", `Opened from D:\a\wt\t1-a1`}},
		"wrapped": {claudeRepository, "/home/me/worktrees/fab28ae721878/t1-a1", "/home/me/a-long-folder/app", []string{
			"│ /home/me/a-long-fol", "│ der/app", "│ Opened from /home/me/worktrees/", "│ fab28ae721878/t1-a1"}},
		"path on its own line": {claudeRepository, "/home/me/worktrees/t1-a1", "/home/me/app", []string{
			"│ /home/me/app", "│ Opened from", "│ /home/me/worktrees/t1-a1"}},
		"wrapped at a space": {claudeRepository, "/home/me/my worktrees/t1-a1", "/home/me/my projects/app one", []string{
			"│ /home/me/my projects/app", "│ one", "│ Opened from /home/me/my", "│ worktrees/t1-a1"}},
	} {
		t.Run(name, func(t *testing.T) {
			var repos []string
			if tc.repo != "" {
				repos = []string{tc.repo}
			}
			no, yes := claudeScreen(t, tc.file, tc.shown...)
			run := runTrust(t, "claude", tc.worktree, repos, func(rt *fakeRuntime) { rt.screen, rt.keyScreens = no, []string{yes, "❯ \n"} })
			if run.trust != "accepted" || run.note != "" || run.saved != "" || !slices.Equal(run.rt.keysSent(), []string{"down", "enter"}) {
				t.Fatalf("trust=%q note=%q saved=%q keys=%q\n%s", run.trust, run.note, run.saved, run.rt.keysSent(), no)
			}
		})
	}
}

func TestClaudeNewTrustScreensThatNameSomethingElseAreLeftAlone(t *testing.T) {
	t.Parallel()
	wt, repo := "/home/me/wt/t1-a1", "/home/me/app"
	from := "Opened from " + wt
	for name, tc := range map[string]struct {
		file, worktree string
		repos, shown   []string
		old, new       string
		trust          string
	}{
		"other folder":               {file: claudeFolder, shown: []string{"/home/me"}, trust: "not pressed"},
		"home folder":                {file: claudeFolder, shown: []string{wt, "This is your home folder, so Yes lasts for this session only."}, trust: "not pressed"},
		"other repository":           {file: claudeRepository, repos: []string{repo}, shown: []string{"/home/me/other", from}, trust: "not pressed"},
		"other worktree":             {file: claudeRepository, repos: []string{repo}, shown: []string{repo, from + "2"}, trust: "not pressed"},
		"repository alone":           {file: claudeRepository, repos: []string{repo}, shown: []string{repo}, trust: "not pressed"},
		"fleet home in a repository": {file: claudeRepository, worktree: repo + "/fleet", shown: []string{repo}, trust: "not pressed"},
		"no project":                 {file: claudeRepository, shown: []string{repo, from}, trust: "not pressed"},
		"a line more":                {file: claudeRepository, repos: []string{repo}, shown: []string{repo, from, "and every other worktree"}, trust: "not pressed"},
		"wider yes":                  {file: claudeRepository, repos: []string{repo}, shown: []string{repo, from}, old: "Yes, I trust this repository", new: "Yes, I trust this repository and my home folder", trust: "not pressed"},
		"wider question":             {file: claudeRepository, repos: []string{repo}, shown: []string{repo, from}, old: "Trust this repository?", new: "Trust this repository and your home folder?", trust: "not asked"},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.worktree == "" {
				tc.worktree = wt
			}
			no, yes := claudeScreen(t, tc.file, tc.shown...)
			for cursor, screen := range map[string]string{"no": no, "yes": yes} {
				if tc.old != "" {
					screen = strings.Replace(screen, tc.old, tc.new, 1)
				}
				run := runTrust(t, "claude", tc.worktree, tc.repos, func(rt *fakeRuntime) { rt.screen = screen })
				if run.trust != tc.trust || len(run.rt.keysSent()) != 0 {
					t.Fatalf("cursor on %s: trust=%q note=%q keys=%q\n%s", cursor, run.trust, run.note, run.rt.keysSent(), screen)
				}
			}
		})
	}
}
