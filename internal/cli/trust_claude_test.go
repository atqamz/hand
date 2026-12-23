package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/state"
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
		"folder":      {claudeFolder, "/home/me/fleet", "", []string{"/home/me/fleet"}},
		"home folder": {claudeFolder, "/home/me", "", []string{"/home/me", "", "This is your home folder, so Yes lasts for this session only."}},
		"repository":  {claudeRepository, "/home/me/wt/t1-a1", "/home/me/app", []string{"/home/me/app", "Opened from /home/me/wt/t1-a1"}},
		"windows":     {claudeRepository, `D:\a\wt\t1-a1`, `D:\a\app`, []string{"D:/a/app", `Opened from D:\a\wt\t1-a1`}},
		"wrapped": {claudeRepository, "/home/me/worktrees/fab28ae721878/t1-a1", "/home/me/a-long-folder/app", []string{
			"│ /home/me/a-long-fol", "│ der/app", "│ Opened from /home/me/worktrees/", "│ fab28ae721878/t1-a1"}},
		"path on its own line": {claudeRepository, "/home/me/worktrees/t1-a1", "/home/me/app", []string{
			"│ /home/me/app", "│ Opened from", "│ /home/me/worktrees/t1-a1"}},
		"wrapped at a space": {claudeRepository, "/home/me/my worktrees/t1-a1", "/home/me/my projects/app one", []string{
			"│ /home/me/my projects/app", "│ one", "│ Opened from /home/me/my", "│ worktrees/t1-a1"}},
		"wrapped over three rows": {claudeRepository, "/home/me/my work trees/fab28ae721878/t1-a1", "/home/me/my big projects/app one", []string{
			"│ /home/me/my", "│ big projects/ap", "│ p one", "│ Opened from /home/me/my work", "│ trees/fab28ae", "│ 721878/t1-a1"}},
		"windows wrapped": {claudeRepository, `C:\Users\Zoë Müller\wt\fab28ae721878\t1-a1`, `C:\Users\Zoë Müller\My Projects\App`, []string{
			"│ c:/users/ZOË", "│ Müller/my", "│ projects/app", `│ Opened from \\?\C:\Users\Zoë`, `│ Müller\wt\fab28ae`, `│ 721878\T1-A1`}},
	} {
		t.Run(name, func(t *testing.T) {
			var repos []string
			if tc.repo != "" {
				repos = []string{tc.repo}
			}
			no, yes := claudeScreen(t, tc.file, tc.shown...)
			run := runTrust(t, "claude", tc.worktree, repos, func(rt *fakeRuntime) { rt.screen, rt.keyScreens = no, []string{yes, "❯ \n"} })
			saved := `claude accepted "Trust this folder?" for folder ` + tc.worktree + "; it saves the trust for this folder in its .claude.json"
			if tc.repo != "" {
				saved = `claude accepted "Trust this repository?" for folder ` + tc.worktree + "; it saves the trust for " + tc.repo + " in its .claude.json"
			}
			if name == "home folder" {
				saved = ""
			}
			if run.trust != "accepted" || run.note != "" || run.saved != saved || !slices.Equal(run.rt.keysSent(), []string{"down", "enter"}) {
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
		"other repository":           {file: claudeRepository, repos: []string{repo}, shown: []string{"/home/me/other", from}, trust: "not pressed"},
		"repository without a space": {file: claudeRepository, repos: []string{"/home/me/my app"}, shown: []string{"/home/me/myapp", from}, trust: "not pressed"},
		"space lost before the wrap": {file: claudeRepository, repos: []string{"/home/me/my app/one"}, shown: []string{"│ /home/me/myapp", "│ /one", "│ " + from}, trust: "not pressed"},
		"worktree without a space":   {file: claudeRepository, worktree: "/home/me/my wt/t1-a1", repos: []string{repo}, shown: []string{repo, "Opened from /home/me/mywt/t1-a1"}, trust: "not pressed"},
		"folder without a space":     {file: claudeFolder, worktree: "/home/me/my fleet", shown: []string{"/home/me/myfleet"}, trust: "not pressed"},
		"windows other drive":        {file: claudeRepository, worktree: `C:\wt\t1-a1`, repos: []string{`C:\my app`}, shown: []string{"│ D:/my", "│ app", `│ Opened from C:\wt\t1-a1`}, trust: "not pressed"},
		"other worktree":             {file: claudeRepository, repos: []string{repo}, shown: []string{repo, from + "2"}, trust: "not pressed"},
		"repository alone":           {file: claudeRepository, repos: []string{repo}, shown: []string{repo}, trust: "not pressed"},
		"fleet home in a repository": {file: claudeRepository, worktree: repo + "/fleet", shown: []string{repo}, trust: "not pressed"},
		"no project":                 {file: claudeRepository, shown: []string{repo, from}, trust: "not pressed"},
		"a line more":                {file: claudeRepository, repos: []string{repo}, shown: []string{repo, from, "and every other worktree"}, trust: "not pressed"},
		"wider yes":                  {file: claudeRepository, repos: []string{repo}, shown: []string{repo, from}, old: "Yes, I trust this repository", new: "Yes, I trust this repository and my home folder", trust: "not pressed"},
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

func claudeCapture(t *testing.T, name string, replace ...string) (no, yes string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "harness", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	no = string(b)
	for i := 0; i < len(replace); i += 2 {
		if !strings.Contains(no, replace[i]) {
			t.Fatalf("%s has no %q:\n%s", name, replace[i], no)
		}
		no = strings.ReplaceAll(no, replace[i], replace[i+1])
	}
	yes = strings.NewReplacer("❯ No", "  No", "  Yes", "❯ Yes").Replace(no)
	if !strings.Contains(no, "❯ No, exit") || !strings.Contains(yes, "❯ Yes, I trust this ") {
		t.Fatalf("%s has other rows:\n%s", name, b)
	}
	return no, yes
}

func TestClaudeRealTrustScreensTakeOnlyWhatHandMayGive(t *testing.T) {
	t.Parallel()
	const (
		oldRepository = "claude-2.1.352-trust-repository.txt"
		oldHome       = "claude-2.1.352-trust-home-repository.txt"
		oldBar        = "claude-2.1.352-trust-repository-wrapped.txt"
		oldSettings   = "claude-2.1.352-trust-repository-settings.txt"
		oldShortened  = "claude-2.1.352-trust-repository-shortened.txt"
		captures      = "/var/tmp/screens.QyQp3V/t/he2e"
		barWt         = captures + "899583647/shm/worktrees/fd7c68ba18eae/t1-a1"
		barApp        = captures + "899583647/a bc/d  ef g/hi j/klm n o/p qr/s t uv/w xy z/a bc/d ef g/hi j/klm n o/p qr/s t uv/w xy z/ab c"
		settingsWt    = captures + "451527541/shm/worktrees/f3eeeefde797e/t1-a1"
		settingsApp   = captures + "451527541/app"
		shortWt       = captures + "2059377314/shm/worktrees/f7e2344da4d88/t1-a1"
		newRepository = "claude-2.1.355-trust-repository.txt"
		newHome       = "claude-2.1.355-trust-home-repository.txt"
		wt            = "/tmp/he2e1/shm/worktrees/ff50aee83902e/t1-a1"
		app           = "/tmp/he2e1/app"
		home          = "/tmp/he2e1/home"
		fleet         = home + "/fleet"
		other         = "claude asks to trust a folder that is not its worktree or project; check the screen"
		wider         = "claude asks for more trust than Hand may give; the operator decides"
		around        = "claude asks to trust the whole repository around the fleet home; Yes would trust all of it, and the operator decides"
	)
	shortApp := captures + "2059377314/プロジェクト my app/é ü/" + strings.Repeat("long", 30) + " end/of it"
	for name, tc := range map[string]struct {
		file, worktree string
		repos, replace []string
		note           string
		ends           bool
	}{
		"own repository":           {file: oldRepository, worktree: wt, repos: []string{app}},
		"harness ends after Enter": {file: oldRepository, worktree: wt, repos: []string{app}, ends: true},
		"another repository named above": {file: oldRepository, worktree: wt, repos: []string{app + "2"}, note: other,
			replace: []string{" This folder is part of the repository at:", " Trust the whole repository:\n " + app + "2\n Saying yes\n This folder is part of the repository at:"}},
		"own repository wrapped at spaces": {file: oldRepository, worktree: wt, repos: []string{"/home/me/my projects/app one"}, replace: []string{" " + app + "\n", " /home/me/my projects/app\n one\n"}},
		"other repository":                 {file: oldRepository, worktree: wt, repos: []string{app + "2"}, note: other},
		"repository without a space":       {file: oldRepository, worktree: wt, repos: []string{"/tmp/he2e1/a pp"}, note: other},
		"repository row not found":         {file: oldRepository, worktree: wt, repos: []string{app}, replace: []string{"is part of the repository at:", "is in the repository:"}, note: other},
		"supervisor in a repository":       {file: oldRepository, worktree: wt, note: around},
		"own repository behind a bar":      {file: oldBar, worktree: barWt, repos: []string{barApp}},
		"other repository behind a bar":    {file: oldBar, worktree: barWt, repos: []string{barApp + "2"}, note: other},
		"own repository of settings":       {file: oldSettings, worktree: settingsWt, repos: []string{settingsApp}},
		"other repository of settings":     {file: oldSettings, worktree: settingsWt, repos: []string{settingsApp + "2"}, note: other},
		"repository claude shortened":      {file: oldShortened, worktree: shortWt, repos: []string{shortApp}, note: other},
		"short home heading": {file: oldSettings, worktree: settingsWt, repos: []string{settingsApp},
			replace: []string{"Trust the whole repository:", "Trust repo and home folder:"}, note: wider},
		"home repository as the project":   {file: oldHome, worktree: fleet, repos: []string{home}, note: wider},
		"home repository, supervisor":      {file: oldHome, worktree: fleet, note: around},
		"new, repository around the fleet": {file: newRepository, worktree: fleet, replace: []string{"\n Opened from /tmp/he2e4054461801/shm/worktrees/fb203888bf860/t1-a1", ""}, note: around},
		"new, home repository as project":  {file: newHome, worktree: fleet, repos: []string{home}, note: wider},
		"new, home repository, supervisor": {file: newHome, worktree: fleet, note: around},
	} {
		t.Run(name, func(t *testing.T) {
			no, yes := claudeCapture(t, tc.file, tc.replace...)
			if tc.note == "" {
				run := runTrust(t, "claude", tc.worktree, tc.repos, func(rt *fakeRuntime) {
					rt.screen, rt.keyScreens = no, []string{yes, "❯ \n"}
					if !tc.ends {
						return
					}
					var end func()
					end = func() {
						if rt.onRead = end; len(rt.keyed) == 2 {
							rt.onRead, rt.readFail = nil, "pane_not_found"
						}
					}
					rt.onRead = end
				})
				asked := `"Quick safety check: Is this a project you created or one you trust?" for folder ` + tc.worktree
				saved, note := "claude accepted "+asked+"; it saves the trust for "+tc.repos[0]+" in its .claude.json", ""
				if tc.ends {
					saved = "claude was sent Enter on " + asked + ", and Hand did not see the screen clear; if it saved the trust, that is for " + tc.repos[0] + " in its .claude.json"
					note = "claude trust screen did not clear; check the screen"
				}
				if run.trust != "accepted" || run.note != note || run.saved != saved || !slices.Equal(run.rt.keysSent(), []string{"down", "enter"}) {
					t.Fatalf("trust=%q note=%q saved=%q keys=%q\n%s", run.trust, run.note, run.saved, run.rt.keysSent(), no)
				}
				return
			}
			for cursor, screen := range map[string]string{"no": no, "yes": yes} {
				run := runTrust(t, "claude", tc.worktree, tc.repos, func(rt *fakeRuntime) { rt.screen = screen })
				if run.trust != "not pressed" || run.note != tc.note || run.saved != "" || len(run.rt.keysSent()) != 0 {
					t.Fatalf("cursor on %s: trust=%q note=%q saved=%q keys=%q\n%s", cursor, run.trust, run.note, run.saved, run.rt.keysSent(), screen)
				}
			}
		})
	}
}

func TestASupervisorResumeSettlesAnOpenTrustScreen(t *testing.T) {
	for name, tc := range map[string]struct {
		accepted bool
		auto     bool
		quoted   string
		send     string
	}{
		"left alone":                {send: "sent after the answer"},
		"left alone, nothing later": {},
		"a worker's screen quoted":  {quoted: "Trust this repository?\n\n /home/me/other\n Opened from /home/me/wt/t1-a1\n\n ❯ No, exit\n   Yes, I trust this repository"},
		"its own screen quoted":     {quoted: "Trust this folder?\n\n FLEET\n\n   No, exit\n ❯ Yes, I trust this folder"},
		"accepted":                  {accepted: true},
		"left alone, automatically": {auto: true},
		"accepted, automatically":   {accepted: true, auto: true},
	} {
		t.Run(name, func(t *testing.T) {
			setWait(t, cli.TrustGrace, 10*time.Millisecond)
			setWait(t, cli.SettleQuiet, 10*time.Millisecond)
			h, rt := newSupervisorFixture(t)
			policy := `{"supervisor":{"autoresume":` + strconv.FormatBool(tc.auto) + `}}`
			if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(policy), 0o644); err != nil {
				t.Fatal(err)
			}
			startClaudeSupervisor(h)
			var no, yes string
			switch {
			case tc.quoted != "":
				no = "⏺ At the last start I saw this screen:\n\n " + strings.Replace(tc.quoted, "FLEET", h.home, 1) + "\n\n Shall I go on?\n\n────\n❯ \n────\n  ? for shortcuts\n"
			case tc.accepted:
				no, yes = claudeScreen(t, claudeFolder, h.home)
			default:
				no, _ = claudeScreen(t, claudeRepository, "/home/me/app", "Opened from "+h.home)
			}
			if tc.auto {
				rt.set(func(rt *fakeRuntime) { rt.status = "blocked" })
				h.ok("supervisor", "send", "--text", "queued before the restart")
			} else {
				h.ok("supervisor", "stop")
			}
			rt.set(func(rt *fakeRuntime) {
				rt.status, rt.screen = "idle", no
				if tc.accepted {
					rt.keyScreens = []string{yes, "❯ \n"}
				}
			})
			var out string
			if tc.auto {
				rt.srv.SetGeneration("gen-2")
				stop := startWatch(t, &attemptFixture{h: h, rt: rt}, "--every", "1h")
				st := openStore(t, h)
				eventually(t, func() bool {
					if tc.accepted {
						return slices.Contains(rt.prompts(), "queued before the restart")
					}
					held, ok, err := st.LatestEvent(context.Background(), "supervisor.held")
					return err == nil && ok && strings.Contains(held.Detail, "asking to trust a folder")
				})
				out, _ = stop()
			} else {
				out = h.ok("supervisor", "resume")
			}
			resumed := slices.ContainsFunc(rt.prompts(), func(p string) bool { return strings.HasPrefix(p, "[hand v1 resume]") })
			events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.blocked", "supervisor.trusted"}, 10)
			if err != nil {
				t.Fatal(err)
			}
			kinds := strings.Join(eventKinds(events), " ")
			if tc.quoted != "" {
				_, noted, err := openStore(t, h).LatestEvent(context.Background(), "supervisor.resumed")
				if err != nil {
					t.Fatal(err)
				}
				if !resumed || !noted || len(rt.keysSent()) != 0 || kinds != "" || strings.Contains(out, "trust:") {
					t.Fatalf("resumed=%v noted=%v keys=%q events=%q\n%s", resumed, noted, rt.keysSent(), kinds, out)
				}
				return
			}
			if tc.accepted {
				has(t, "resume", out, "accepted", "saves the trust for this folder in its .claude.json")
				if !resumed || !slices.Equal(rt.keysSent(), []string{"down", "enter"}) || kinds != "supervisor.trusted" {
					t.Fatalf("resumed=%v keys=%q events=%q", resumed, rt.keysSent(), kinds)
				}
				return
			}
			has(t, "resume", out, "not pressed", "hand attach supervisor")
			if resumed || slices.Contains(rt.prompts(), "queued before the restart") || len(rt.keysSent()) != 0 || kinds != "supervisor.blocked" {
				t.Fatalf("resumed=%v keys=%q events=%q", resumed, rt.keysSent(), kinds)
			}
			rt.set(func(rt *fakeRuntime) { rt.screen = "❯ \n" })
			later := tc.send
			if later != "" {
				h.ok("supervisor", "send", "--text", later)
			}
			if tc.auto {
				later = "queued before the restart"
			}
			startWatch(t, &attemptFixture{h: h, rt: rt}, "--every", "30ms")
			eventually(t, func() bool {
				prompts := rt.prompts()
				return slices.ContainsFunc(prompts, isResumeNote) && (later == "" || slices.Contains(prompts, later))
			})
			want := explains(rt) + 8
			eventually(t, func() bool { return explains(rt) >= want })
			prompts := rt.prompts()
			prompts = prompts[max(0, slices.IndexFunc(prompts, isResumeNote)):]
			if later == "" && len(prompts) != 1 || later != "" && (len(prompts) != 2 || prompts[1] != later) || tc.auto != strings.Contains(prompts[0], "Before repeating") {
				t.Fatalf("prompts = %q", prompts)
			}
			noted, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.resumed"}, 10)
			if err != nil || len(noted) != 1 || noted[0].Detail != "s2: continues s1" {
				t.Fatalf("supervisor.resumed = %v, %v", noted, err)
			}
		})
	}
}

func isResumeNote(prompt string) bool { return strings.HasPrefix(prompt, "[hand v1 resume]") }

func eventKinds(events []state.Event) []string {
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}
