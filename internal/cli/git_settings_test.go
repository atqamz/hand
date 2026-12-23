package cli_test

import (
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func (fx *attemptFixture) startT1() (string, string, int) {
	fx.h.t.Helper()
	return fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
}

func TestAStartIsRefusedForEverySettingBeforeAnythingRuns(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	for _, pattern := range gitcfg.Listed {
		key, value := plant(pattern, command)
		restore := plantConfig(t, fx.repo, [2]string{key, value})
		out, errOut, code := fx.startT1()
		if code != 2 || out != "" || !strings.Contains(errOut, strconv.Quote(strings.ToLower(key))) || !strings.Contains(errOut, "Hand ran nothing") || !strings.Contains(errOut, "`hand project trust app`") {
			t.Errorf("%s: code=%d out=%q stderr=%q", key, code, out, errOut)
		}
		restore()
	}
	nothingRan(t, log)
	if _, err := os.Stat(filepath.Dir(fx.h.worktree("t1-a1"))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a worktree folder was made: %v", err)
	}
	if list := fx.h.ok("attempt", "list"); strings.Contains(list, "a1,") {
		t.Fatalf("a refused start left an attempt: %q", list)
	}
	if out, _, code := fx.startT1(); code != 0 || !strings.Contains(out, "status: running") {
		t.Fatalf("after the settings were removed: code=%d out=%q", code, out)
	}
}

func TestTrustingAcceptsTheSettingsAndTheStartRuns(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	gitIn(t, fx.repo, "config", "core.sshCommand", command)
	gitIn(t, fx.repo, "config", "--add", "filter.x.smudge", "cat")
	gitIn(t, fx.repo, "config", "--add", "filter.x.smudge", "tr a b")
	if _, errOut, code := fx.startT1(); code != 2 || !strings.Contains(errOut, `"core.sshcommand", "filter.x.smudge"`) || strings.Contains(errOut, command) {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	out := fx.h.ok("project", "trust", "app")
	for _, want := range []string{"project: app\n", "status: accepted\n", "settings[3]{setting,value}:\n", "  core.sshcommand," + toon.Value(command) + "\n", "  filter.x.smudge,cat\n", "  filter.x.smudge,tr a b\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("trust = %q, missing %q", out, want)
		}
	}
	if again := fx.h.ok("project", "trust", "app"); !strings.Contains(again, "status: unchanged\n") || !strings.Contains(again, "settings[3]") {
		t.Fatalf("second trust = %q", again)
	}
	if out, errOut, code := fx.startT1(); code != 0 || !strings.Contains(out, "status: running") {
		t.Fatalf("start after trust: code=%d out=%q stderr=%q", code, out, errOut)
	}
	nothingRan(t, log)
	if recent := fx.h.ok("orient"); !strings.Contains(recent, ",project.trusted,") {
		t.Fatalf("orient = %q", recent)
	}
	gitIn(t, fx.repo, "config", "core.sshCommand", command+" -v")
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 3 {
		t.Fatalf("clean of a live attempt: code=%d stderr=%q", code, errOut)
	}
	fx.h.ok("attempt", "stop", "a1")
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 2 || !strings.Contains(errOut, `"core.sshcommand"`) {
		t.Fatalf("clean after a change: code=%d stderr=%q", code, errOut)
	}
}

func TestSettingsPresentBeforeRegistrationAreNeverRefused(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	late := gitRepo(t)
	for _, kv := range [][2]string{
		{"core.sshCommand", command},
		{"credential.helper", command},
		{"hook.x.command", command},
		{"filter.lfs.clean", "git-lfs clean -- %f"},
		{"filter.lfs.smudge", "git-lfs smudge -- %f"},
		{"filter.lfs.process", "git-lfs filter-process"},
		{"filter.lfs.required", "true"},
	} {
		gitIn(t, late, "config", "--add", kv[0], kv[1])
	}
	fx.h.ok("project", "add", "late", late)
	fx.h.ok("task", "add", "late", "Later work")
	fx.h.ok("task", "start", "t2")
	out := fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2")
	for _, want := range []string{"attempt: a1", "task: t2", "status: running", "branch: " + fx.h.branch("t2-a1")} {
		if !strings.Contains(out, want) {
			t.Fatalf("start = %q, missing %q", out, want)
		}
	}
	if _, err := os.Stat(filepath.Join(fx.h.worktree("t2-a1"), ".git")); err != nil {
		t.Fatalf("worktree not created: %v", err)
	}
	if got := fx.h.ok("project", "trust", "late"); !strings.Contains(got, "status: unchanged\n") || !strings.Contains(got, "settings[6]") {
		t.Fatalf("trust = %q", got)
	}
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	nothingRan(t, log)
}

func TestAProjectWithNothingRecordedAdoptsWhatIsThereOnTheFirstGitRun(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	gitIn(t, fx.repo, "config", "core.sshCommand", command)
	db, err := sql.Open("sqlite", "file:"+filepath.Join(fx.h.home, "hand.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE project SET settings = ''`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if doc := fx.h.ok("project", "list"); !strings.Contains(doc, "app,") {
		t.Fatalf("list = %q", doc)
	}
	if out, errOut, code := fx.startT1(); code != 0 || !strings.Contains(out, "status: running") {
		t.Fatalf("first run: code=%d out=%q stderr=%q", code, out, errOut)
	}
	if recent := fx.h.ok("orient"); !strings.Contains(recent, ",project.adopted,") {
		t.Fatalf("orient = %q", recent)
	}
	fx.h.ok("attempt", "stop", "a1")
	gitIn(t, fx.repo, "config", "core.pager", command)
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 2 || !strings.Contains(errOut, `"core.pager"`) || strings.Contains(errOut, "core.sshcommand") {
		t.Fatalf("after the adoption: code=%d stderr=%q", code, errOut)
	}
	nothingRan(t, log)
}

func TestCleanIsRefusedAndRemovesNothingWhileASettingIsChanged(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	wt := fx.h.worktree("t1-a1")
	gitIn(t, fx.repo, "config", "filter.x.clean", command)
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 2 || !strings.Contains(errOut, `"filter.x.clean"`) {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("a refused clean removed the worktree: %v", err)
	}
	gitIn(t, fx.repo, "config", "--unset", "filter.x.clean")
	gitIn(t, fx.repo, "config", "extensions.worktreeConfig", "true")
	gitIn(t, wt, "config", "--worktree", "diff.x.textconv", command)
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 2 || !strings.Contains(errOut, `"diff.x.textconv (worktree)"`) || !strings.Contains(errOut, "delete the worktree's folder") {
		t.Fatalf("worktree setting: code=%d stderr=%q", code, errOut)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("a refused clean removed the worktree: %v", err)
	}
	if out := fx.h.ok("project", "trust", "app"); !strings.Contains(out, "status: unchanged\n") {
		t.Fatalf("trust cannot accept a worktree's own setting: %q", out)
	}
	gitIn(t, wt, "config", "--worktree", "--unset", "diff.x.textconv")
	if out := fx.h.ok("attempt", "clean", "a1"); !strings.Contains(out, "removed: ") {
		t.Fatalf("clean = %q", out)
	}
	nothingRan(t, log)
}

func TestCleanOfAWorktreeFolderDeletedByHandNeedsNoCheckOfIt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	wt := fx.h.worktree("t1-a1")
	gitIn(t, fx.repo, "config", "extensions.worktreeConfig", "true")
	gitIn(t, wt, "config", "--worktree", "filter.x.clean", command)
	if _, errOut, code := fx.h.run("attempt", "clean", "--discard", "a1"); code != 2 || !strings.Contains(errOut, `"filter.x.clean (worktree)"`) {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	if out := fx.h.ok("attempt", "clean", "a1"); !strings.Contains(out, "removed: ") {
		t.Fatalf("clean = %q", out)
	}
	nothingRan(t, log)
}

func TestIncludedSettingsAreCheckedAndTrustedLikeAnyOther(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	extra := filepath.Join(t.TempDir(), "extra.cfg")
	if err := os.WriteFile(extra, []byte("[core]\n\teditor = vi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, fx.repo, "config", "include.path", filepath.ToSlash(extra))
	fx.h.ok("project", "trust", "app")
	if out, _, code := fx.startT1(); code != 0 || !strings.Contains(out, "status: running") {
		t.Fatalf("start with a trusted include: code=%d out=%q", code, out)
	}
	fx.h.ok("attempt", "stop", "a1")
	if err := os.WriteFile(extra, []byte("[core]\n\teditor = vi\n[filter \"x\"]\n\tsmudge = "+command+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := fx.h.run("attempt", "clean", "a1"); code != 2 || !strings.Contains(errOut, `"filter.x.smudge"`) {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	nothingRan(t, log)
}

func TestASettingIncludedByBranchDoesNotRefuseAStart(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	extra := filepath.Join(t.TempDir(), "main.cfg")
	if err := os.WriteFile(extra, []byte("[credential]\n\thelper = store\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, fx.repo, "config", "includeIf.onbranch:main.path", filepath.ToSlash(extra))
	fx.h.ok("project", "trust", "app")
	if out, errOut, code := fx.startT1(); code != 0 || !strings.Contains(out, "status: running") {
		t.Fatalf("start: code=%d out=%q stderr=%q", code, out, errOut)
	}
	fx.h.ok("attempt", "stop", "a1")
	if err := os.RemoveAll(fx.h.worktree("t1-a1")); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("attempt", "clean", "a1")
	if out, errOut, code := fx.h.run("attempt", "start", "--continue", "a1", "--prompt-file", fx.brief, "t1"); code != 0 || !strings.Contains(out, "status: running") {
		t.Fatalf("continue: code=%d out=%q stderr=%q", code, out, errOut)
	}
}

func TestInitLeavesAProjectWhoseSettingsChangedUnrepaired(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	fx.start()
	gitIn(t, fx.repo, "config", "filter.x.process", command)
	out := fx.h.ok("init")
	if !strings.Contains(out, "Worktrees of project app were not repaired because its git settings changed") || !strings.Contains(out, "`hand project trust app`") {
		t.Fatalf("init = %q", out)
	}
	fx.h.ok("project", "trust", "app")
	if out := fx.h.ok("init"); strings.Contains(out, "not repaired") {
		t.Fatalf("init after trust = %q", out)
	}
	nothingRan(t, log)
}

func TestAReportFromAWorktreeRunsNoConfiguredProgram(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	fx.start()
	var all [][2]string
	for _, pattern := range gitcfg.Listed {
		key, value := plant(pattern, command)
		all = append(all, [2]string{key, value})
	}
	plantConfig(t, fx.repo, all...)
	if err := os.WriteFile(filepath.Join(fx.repo, ".git", "info", "attributes"), []byte("* filter=x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.h.cwd = fx.h.worktree("t1-a1")
	if out := fx.h.ok("report", "add", "--status", "progress", "--text", "halfway"); !strings.Contains(out, "attempt: a1") {
		t.Fatalf("report = %q", out)
	}
	nothingRan(t, log)
}

func TestCleanWorksWhereAWorktreeReadsLessThanTheProjectsFolder(t *testing.T) {
	t.Parallel()
	onBranch := func(string) string { return "onbranch:main" }
	for name, row := range map[string]struct {
		condition func(repo string) string
		base      bool
	}{
		"by branch":                  {condition: onBranch},
		"by folder":                  {condition: func(repo string) string { return "gitdir:**/" + filepath.Base(repo) + "/.git" }},
		"added to a value both read": {condition: onBranch, base: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			extra := filepath.Join(t.TempDir(), "extra.cfg")
			if err := os.WriteFile(extra, []byte("[credential]\n\thelper = store\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if row.base {
				gitIn(t, fx.repo, "config", "credential.helper", "cache")
			}
			gitIn(t, fx.repo, "config", "includeIf."+row.condition(fx.repo)+".path", filepath.ToSlash(extra))
			if got := gitIn(t, fx.repo, "config", "--includes", "--get", "credential.helper"); got != "store" {
				t.Fatalf("the condition does not apply in the project's folder: %q", got)
			}
			fx.h.ok("project", "trust", "app")
			fx.start()
			fx.h.ok("attempt", "stop", "a1")
			st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			_, dirty := cli.CleanHooks(fx.h.env(io.Discard, io.Discard), fx.h.home, "", st)
			if lines, err := dirty(t.Context(), 1); err != nil || len(lines) != 0 {
				t.Fatalf("dirty list = %q, %v", lines, err)
			}
			if out := fx.h.ok("attempt", "clean", "a1"); !strings.Contains(out, "removed: ") {
				t.Fatalf("clean = %q", out)
			}
		})
	}
}

func TestCleanRunsNothingThatOnlyAWorktreeReads(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		key      string
		plant    func(t *testing.T, repo, wt, included, command string)
		accepted string
		trust    bool
	}{
		"in the worktree's own configuration": {key: "filter.x.clean (worktree)", plant: func(t *testing.T, repo, wt, _, command string) {
			gitIn(t, repo, "config", "extensions.worktreeConfig", "true")
			gitIn(t, wt, "config", "--worktree", "filter.x.clean", command)
		}},
		"in a file only the worktree includes": {key: "filter.x.clean", plant: func(t *testing.T, _, _, included, command string) {
			gitIn(t, filepath.Dir(included), "config", "-f", included, "filter.x.clean", command)
		}},
		"over a value the project's folder reads": {key: "filter.x.clean", accepted: "cat", plant: func(t *testing.T, _, _, included, command string) {
			gitIn(t, filepath.Dir(included), "config", "-f", included, "filter.x.clean", command)
		}},
		"in the project's own configuration": {key: "filter.x.clean", trust: true, plant: func(t *testing.T, repo, _, _, command string) {
			gitIn(t, repo, "config", "filter.x.clean", command)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			command, log := markerCommand(t)
			for file, content := range map[string]string{".gitattributes": "f filter=x\n", "f": "x\n"} {
				if err := os.WriteFile(filepath.Join(fx.repo, file), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			gitIn(t, fx.repo, "add", ".gitattributes", "f")
			gitIn(t, fx.repo, "commit", "-q", "-m", "file")
			gitIn(t, fx.repo, "push", "-q", "origin", "main")
			dir := t.TempDir()
			onlyMain, onlyWorktree := filepath.Join(dir, "main.cfg"), filepath.Join(dir, "worktree.cfg")
			for file, content := range map[string]string{onlyMain: "[credential]\n\thelper = store\n", onlyWorktree: ""} {
				if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if row.accepted != "" {
				gitIn(t, fx.repo, "config", "filter.x.clean", row.accepted)
			}
			gitIn(t, fx.repo, "config", "includeIf.onbranch:main.path", filepath.ToSlash(onlyMain))
			gitIn(t, fx.repo, "config", "includeIf.onbranch:hand/**.path", filepath.ToSlash(onlyWorktree))
			fx.h.ok("project", "trust", "app")
			fx.start()
			fx.h.ok("attempt", "stop", "a1")
			wt := fx.h.worktree("t1-a1")
			row.plant(t, fx.repo, wt, onlyWorktree, command)
			if err := os.Chtimes(filepath.Join(wt, "f"), time.Unix(0, 0), time.Unix(0, 0)); err != nil {
				t.Fatal(err)
			}
			want := []string{`"` + row.key + `"`, string(filepath.Separator) + `t1-a1" --no-pager config --show-origin`, "delete the worktree's folder"}
			if row.trust {
				want = []string{`"` + row.key + `"`, "Read them in ", ", then accept them with `hand project trust app`"}
			}
			for _, args := range [][]string{{"attempt", "clean", "a1"}, {"attempt", "clean", "--discard", "a1"}} {
				_, errOut, code := fx.h.run(args...)
				nothingRan(t, log)
				for _, w := range want {
					if code != 2 || !strings.Contains(errOut, w) {
						t.Fatalf("%q: code=%d stderr=%q, missing %q", args, code, errOut, w)
					}
				}
			}
			if row.trust {
				gitIn(t, fx.repo, "config", "filter.x.clean", "cat")
				fx.h.ok("project", "trust", "app")
			} else if err := os.RemoveAll(wt); err != nil {
				t.Fatal(err)
			}
			if out := fx.h.ok("attempt", "clean", "a1"); !strings.Contains(out, "removed: ") {
				t.Fatalf("clean after the advice = %q", out)
			}
			nothingRan(t, log)
		})
	}
}

func TestCleanRunsNothingThatOnlyARepointedWorktreeAllows(t *testing.T) {
	remote := func(t *testing.T, fx *attemptFixture, wt, copied, url string) {
		if err := os.WriteFile(filepath.Join(wt, "new"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, wt, "add", "new")
		gitIn(t, wt, "commit", "-q", "-m", "work")
		tree := gitIn(t, wt, "rev-parse", "HEAD^{tree}")
		config := filepath.Join(copied, "config")
		gitIn(t, fx.repo, "config", "-f", config, "remote.x.url", url)
		gitIn(t, fx.repo, "config", "-f", config, "remote.x.promisor", "true")
		if err := os.Remove(filepath.Join(copied, "objects", tree[:2], tree[2:])); err != nil {
			t.Fatal(err)
		}
	}
	for name, row := range map[string]struct {
		accept func(t *testing.T, fx *attemptFixture, command string)
		plant  func(t *testing.T, fx *attemptFixture, wt, copied, command string)
		key    string
		env    string
	}{
		"a protocol switched off": {key: "protocol.ext.allow",
			accept: func(t *testing.T, fx *attemptFixture, _ string) {
				gitIn(t, fx.repo, "config", "protocol.allow", "always")
				gitIn(t, fx.repo, "config", "protocol.ext.allow", "never")
			},
			plant: func(t *testing.T, fx *attemptFixture, wt, copied, command string) {
				gitIn(t, fx.repo, "config", "-f", filepath.Join(copied, "config"), "--unset", "protocol.ext.allow")
				remote(t, fx, wt, copied, "ext::"+command)
			}},
		"an ssh command that holds ssh back": {key: "core.sshcommand", env: "GIT_SSH",
			accept: func(t *testing.T, fx *attemptFixture, _ string) {
				gitIn(t, fx.repo, "config", "core.sshCommand", "false")
			},
			plant: func(t *testing.T, fx *attemptFixture, wt, copied, _ string) {
				gitIn(t, fx.repo, "config", "-f", filepath.Join(copied, "config"), "--unset", "core.sshCommand")
				remote(t, fx, wt, copied, "ssh://worker.invalid/x")
			}},
		"a filter switched off in info/attributes": {key: ".git/info/attributes",
			accept: func(t *testing.T, fx *attemptFixture, command string) {
				for file, content := range map[string]string{".gitattributes": "f filter=x\n", "f": "x\n"} {
					if err := os.WriteFile(filepath.Join(fx.repo, file), []byte(content), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				gitIn(t, fx.repo, "add", ".gitattributes", "f")
				gitIn(t, fx.repo, "commit", "-q", "-m", "file")
				gitIn(t, fx.repo, "push", "-q", "origin", "main")
				gitIn(t, fx.repo, "config", "filter.x.clean", command)
				if err := os.MkdirAll(filepath.Join(fx.repo, ".git", "info"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(fx.repo, ".git", "info", "attributes"), []byte("f -filter\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			plant: func(t *testing.T, _ *attemptFixture, wt, copied, _ string) {
				if err := os.Remove(filepath.Join(copied, "info", "attributes")); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(filepath.Join(wt, "f"), time.Unix(0, 0), time.Unix(0, 0)); err != nil {
					t.Fatal(err)
				}
			}},
	} {
		t.Run(name, func(t *testing.T) {
			command, log := markerCommand(t)
			if row.env != "" {
				t.Setenv(row.env, command)
			} else {
				t.Parallel()
			}
			fx := newAttemptFixture(t)
			row.accept(t, fx, command)
			fx.h.ok("project", "trust", "app")
			fx.start()
			fx.h.ok("attempt", "stop", "a1")
			wt := fx.h.worktree("t1-a1")
			copied := filepath.Join(t.TempDir(), "copy")
			if err := os.CopyFS(copied, os.DirFS(filepath.Join(fx.repo, ".git"))); err != nil {
				t.Fatal(err)
			}
			gitdir := "gitdir: " + filepath.ToSlash(filepath.Join(copied, "worktrees", "t1-a1")) + "\n"
			if err := os.WriteFile(filepath.Join(wt, ".git"), []byte(gitdir), 0o644); err != nil {
				t.Fatal(err)
			}
			row.plant(t, fx, wt, copied, command)
			_, errOut, code := fx.h.run("attempt", "clean", "a1")
			nothingRan(t, log)
			if code != 2 || !strings.Contains(errOut, `"`+row.key+`"`) {
				t.Fatalf("code=%d stderr=%q", code, errOut)
			}
			if hint := "rev-parse --git-path info/attributes"; strings.Contains(errOut, hint) != (row.key == ".git/info/attributes") {
				t.Fatalf("the way to the attributes file: stderr=%q", errOut)
			}
		})
	}
}
