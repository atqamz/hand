package cli_test

import (
	"bytes"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
)

func projectSkill(t *testing.T) (h *harness, repo, src string) {
	t.Helper()
	h, repo = projectHarness(t)
	src = skillSource(t, "notes", "one")
	h.ok("skills", "add", src)
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "skills")
	return h, repo, src
}

func staleStats(t *testing.T, dir string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1, 0)
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.Name() == ".git" && d.IsDir():
			return filepath.SkipDir
		case d.Name() == ".git", d.IsDir():
			return nil
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		t.Fatal(err)
	}
}

func commitFilterAttributes(t *testing.T, repo string) {
	t.Helper()
	writeFiles(t, repo, map[string]string{".gitattributes": "* filter=x\n"})
	gitIn(t, repo, "add", ".gitattributes")
	gitIn(t, repo, "commit", "-q", "-m", "attributes")
}

var latestSum = regexp.MustCompile(`--yes notes@([0-9a-f]+)`)

func TestSkillsRunNoProgramPlantedInAProject(t *testing.T) {
	t.Parallel()
	plants := map[string]struct {
		setting       string
		accept, plant func(t *testing.T, h *harness, repo, command string)
	}{
		"config": {
			setting: "filter.x.clean",
			accept: func(t *testing.T, _ *harness, repo, _ string) {
				commitFilterAttributes(t, repo)
			},
			plant: func(t *testing.T, _ *harness, repo, command string) {
				gitIn(t, repo, "config", "filter.x.clean", command)
			},
		},
		"info attributes": {
			setting: ".git/info/attributes",
			accept: func(t *testing.T, h *harness, repo, command string) {
				gitIn(t, repo, "config", "filter.x.clean", command)
				h.ok("project", "trust", "app")
			},
			plant: func(t *testing.T, _ *harness, repo, _ string) {
				writeFiles(t, repo, map[string]string{".git/info/attributes": "* filter=x\n"})
			},
		},
	}
	attemptWorktree := func(t *testing.T, h *harness, repo, src string) (string, string) {
		wt := filepath.Join(h.vars["SECONDHAND_HOME"], "worktrees", "f0000000000aa", "t1-a1")
		gitIn(t, repo, "worktree", "add", "-q", wt)
		h.cwd = wt
		rel, err := filepath.Rel(repo, src)
		if err != nil {
			t.Fatal(err)
		}
		src = filepath.Join(wt, rel)
		writeFiles(t, src, skillFiles("notes", "one"))
		return wt, src
	}
	copyRepository := func(t *testing.T, repo string) string {
		repository := filepath.Join(t.TempDir(), "copy")
		if err := os.CopyFS(filepath.Join(repository, ".git"), os.DirFS(filepath.Join(repo, ".git"))); err != nil {
			t.Fatal(err)
		}
		return repository
	}
	changeCommondir := func(t *testing.T, repo, wt string) string {
		planted := copyRepository(t, repo)
		writeFiles(t, repo, map[string]string{".git/worktrees/" + filepath.Base(wt) + "/commondir": filepath.ToSlash(filepath.Join(planted, ".git")) + "\n"})
		return planted
	}
	forms := map[string]struct {
		flags   []string
		trust   string
		enter   func(t *testing.T, h *harness, repo string) (checkout string)
		attempt func(t *testing.T, h *harness, repo, src string) (checkout, source string)
		repoint func(t *testing.T, repo, checkout string) (planted string)
		matched bool
	}{
		"--project": {
			flags: []string{"--project", "app"},
			trust: "`hand project trust app`",
			enter: func(_ *testing.T, h *harness, repo string) string {
				h.cwd = ""
				return repo
			},
		},
		"in the checkout": {
			trust: "`hand project trust app`",
			enter: func(_ *testing.T, _ *harness, repo string) string { return repo },
		},
		"below the checkout, outside every fleet home": {
			trust: "`hand --home \"",
			enter: func(_ *testing.T, h *harness, repo string) string {
				h.vars["HAND_HOME"] = ""
				h.cwd = filepath.Join(repo, ".agents", "skills")
				return repo
			},
		},
		"in a worktree of the project": {
			trust: "`hand project trust app`",
			enter: func(t *testing.T, h *harness, repo string) string {
				wt := filepath.Join(filepath.Dir(repo), "wt")
				gitIn(t, repo, "worktree", "add", "-q", wt)
				h.cwd = wt
				return wt
			},
		},
		"in a worktree of the project with a changed commondir file": {
			matched: true,
			repoint: changeCommondir,
			enter: func(t *testing.T, h *harness, repo string) string {
				wt := filepath.Join(filepath.Dir(repo), "wt")
				gitIn(t, repo, "worktree", "add", "-q", wt)
				h.cwd = wt
				return wt
			},
		},
		"in an attempt's worktree with a changed .git file": {
			attempt: attemptWorktree,
			repoint: func(t *testing.T, repo, wt string) string {
				planted := copyRepository(t, repo)
				writeFiles(t, wt, map[string]string{".git": "gitdir: " + filepath.ToSlash(filepath.Join(planted, ".git", "worktrees", filepath.Base(wt))) + "\n"})
				return planted
			},
		},
		"in an attempt's worktree with a changed commondir file": {
			attempt: attemptWorktree,
			matched: true,
			repoint: changeCommondir,
		},
		"in an attempt's worktree folder replaced by a link": {
			attempt: attemptWorktree,
			repoint: func(t *testing.T, repo, wt string) string {
				planted := filepath.Join(t.TempDir(), "copy")
				if err := os.Rename(wt, planted); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(planted, ".git")); err != nil {
					t.Fatal(err)
				}
				if err := os.CopyFS(filepath.Join(planted, ".git"), os.DirFS(filepath.Join(repo, ".git"))); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(planted, wt); err != nil {
					t.Skip("cannot make a link: " + err.Error())
				}
				return planted
			},
		},
	}
	for plantName, p := range plants {
		for formName, form := range forms {
			t.Run(plantName+" "+formName, func(t *testing.T) {
				t.Parallel()
				h, repo, src := projectSkill(t)
				command, log := markerCommand(t)
				p.accept(t, h, repo, command)
				var checkout string
				if form.attempt != nil {
					checkout, src = form.attempt(t, h, repo, src)
				} else {
					checkout = form.enter(t, h, repo)
				}
				run := func(args ...string) (string, string, int) {
					return h.run(append(append([]string{"skills", args[0]}, form.flags...), args[1:]...)...)
				}
				writeFiles(t, src, skillFiles("notes", "two"))
				out, errOut, code := run("sync")
				sum := latestSum.FindStringSubmatch(out)
				if code != 0 || sum == nil {
					t.Fatalf("sync before the plant: code=%d out=%q stderr=%q", code, out, errOut)
				}
				planted, want := repo, []string{`"` + p.setting + `"`, "Hand ran nothing", form.trust}
				if form.repoint != nil {
					planted, want = form.repoint(t, repo, checkout), []string{"Hand ran nothing", "no fleet has a record of"}
				}
				if form.matched {
					want = []string{`"` + p.setting + `"`, "Hand ran nothing"}
				}
				p.plant(t, h, planted, command)
				other := skillSource(t, "other", "one")
				for _, args := range [][]string{{"list"}, {"outdated"}, {"propose", "notes"}, {"add", other}, {"update"}, {"sync", "--yes", "notes@" + sum[1]}, {"remove", "notes"}} {
					staleStats(t, checkout)
					_, errOut, code := run(args...)
					if ran, err := os.ReadFile(log); err == nil {
						t.Errorf("%s: a planted program ran: %q", args[0], ran)
						_ = os.Remove(log)
					}
					if code != 2 || slices.ContainsFunc(want, func(part string) bool { return !strings.Contains(errOut, part) }) {
						t.Errorf("%s: code=%d stderr=%q", args[0], code, errOut)
					}
				}
				if got := readSkill(t, skillPath(checkout, ".agents", "notes")); !strings.Contains(got, "one") {
					t.Errorf("a refused command changed the skill: %q", got)
				}
			})
		}
	}
}

func TestSkillsRunNoProgramWhenTheSharedConfigMovesTheCheckout(t *testing.T) {
	t.Parallel()
	h, repo, _ := projectSkill(t)
	command, log := markerCommand(t)
	other := filepath.Join(t.TempDir(), "other")
	if err := os.CopyFS(other, os.DirFS(repo)); err != nil {
		t.Fatal(err)
	}
	commitFilterAttributes(t, other)
	gitIn(t, other, "config", "filter.x.clean", command)
	staleStats(t, other)
	gitIn(t, repo, "config", "core.worktree", other)
	_, errOut, code := h.run("skills", "remove", "notes")
	nothingRan(t, log)
	if code != 2 || !strings.Contains(errOut, `"filter.x.clean"`) {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestSkillsReadTheSettingsAgainBeforeEachGitStatus(t *testing.T) {
	t.Parallel()
	h, repo, first := projectSkill(t)
	second := skillSource(t, "zeta", "one")
	h.ok("skills", "add", second)
	commitFilterAttributes(t, repo)
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "zeta")
	writeFiles(t, first, skillFiles("notes", "two"))
	writeFiles(t, second, skillFiles("zeta", "two"))
	command, log := markerCommand(t)
	var out, errOut bytes.Buffer
	env := h.env(&out, &errOut)
	planted := false
	env.Now = func() time.Time {
		if !planted {
			planted = true
			gitIn(t, repo, "config", "filter.x.clean", command)
			staleStats(t, repo)
		}
		return h.clock()
	}
	code := cli.Run([]string{"skills", "update"}, env)
	nothingRan(t, log)
	if code != 3 || !strings.Contains(out.String(), "notes,updated") || !strings.Contains(out.String(), "zeta,refused") || !strings.Contains(out.String(), "filter.x.clean") {
		t.Fatalf("code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
}

func TestSkillsAcceptTrustedSettingsAndLeaveOtherCheckoutsAlone(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(t *testing.T, h *harness, repo string){
		"trusted": func(t *testing.T, h *harness, repo string) {
			gitIn(t, repo, "config", "core.sshCommand", "ssh -i k")
			gitIn(t, repo, "config", "filter.x.clean", "cat")
			h.ok("project", "trust", "app")
		},
		"trusted, outside every fleet home": func(t *testing.T, h *harness, repo string) {
			gitIn(t, repo, "config", "filter.x.clean", "cat")
			h.ok("project", "trust", "app")
			h.vars["HAND_HOME"] = ""
		},
		"no project of any fleet": func(t *testing.T, h *harness, _ string) {
			h.cwd = gitRepo(t)
			gitIn(t, h.cwd, "config", "filter.x.clean", "cat")
		},
		"no fleet at all": func(t *testing.T, h *harness, _ string) {
			h.vars["HAND_HOME"], h.vars["SECONDHAND_HOME"] = "", t.TempDir()
			h.cwd = gitRepo(t)
			gitIn(t, h.cwd, "config", "filter.x.clean", "cat")
		},
		"a home that is no fleet": func(t *testing.T, h *harness, _ string) {
			h.vars["HAND_HOME"], h.vars["SECONDHAND_HOME"] = t.TempDir(), t.TempDir()
			h.cwd = gitRepo(t)
		},
		"another fleet cannot be read": func(t *testing.T, h *harness, _ string) {
			other := t.TempDir()
			writeFiles(t, other, map[string]string{"hand.db": "not a database, and long enough to be read as one"})
			writeFiles(t, h.vars["SECONDHAND_HOME"], map[string]string{"index/f0000000000bb": other + "\n"})
		},
		"an unchanged attempt's worktree": func(t *testing.T, h *harness, repo string) {
			h.cwd = filepath.Join(h.vars["SECONDHAND_HOME"], "worktrees", "f0000000000aa", "t1-a1")
			gitIn(t, repo, "worktree", "add", "-q", h.cwd)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, repo := projectHarness(t)
			set(t, h, repo)
			src := skillSource(t, "notes", "one")
			h.ok("skills", "add", src)
			gitIn(t, h.cwd, "add", "-A")
			gitIn(t, h.cwd, "commit", "-q", "-m", "skills")
			writeFiles(t, src, skillFiles("notes", "two"))
			if out := h.ok("skills", "update"); !strings.Contains(out, "notes,updated") {
				t.Fatalf("update = %q", out)
			}
			gitIn(t, h.cwd, "add", "-A")
			gitIn(t, h.cwd, "commit", "-q", "-m", "update")
			if out := h.ok("skills", "remove", "notes"); !strings.Contains(out, "notes,removed") {
				t.Fatalf("remove = %q", out)
			}
		})
	}
}

func TestSkillsStopWhenTheCurrentFleetCannotBeRead(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		damage func(t *testing.T, database string)
		code   int
		want   string
	}{
		"damaged": {
			damage: func(t *testing.T, database string) {
				writeFiles(t, filepath.Dir(database), map[string]string{"hand.db": "not a database, and long enough to be read as one"})
			},
			code: 2,
			want: "hand.db",
		},
		"newer": {
			damage: func(t *testing.T, database string) {
				db, err := sql.Open("sqlite", database)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec("PRAGMA user_version=9999"); err != nil {
					t.Fatal(err)
				}
			},
			code: 2,
			want: "newer than this hand",
		},
		"gone": {
			damage: func(t *testing.T, database string) {
				if err := os.Remove(database); err != nil {
					t.Fatal(err)
				}
			},
			code: 3,
			want: "no hand home at",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, repo, _ := projectSkill(t)
			command, log := markerCommand(t)
			commitFilterAttributes(t, repo)
			gitIn(t, repo, "config", "filter.x.clean", command)
			staleStats(t, repo)
			database := filepath.Join(h.home, "hand.db")
			tc.damage(t, database)
			_, errOut, code := h.run("skills", "remove", "notes")
			nothingRan(t, log)
			if code != tc.code || !strings.Contains(errOut, tc.want) {
				t.Fatalf("code=%d stderr=%q", code, errOut)
			}
		})
	}
}

func TestSkillsAddLeavesOutTheGitFileOfALocalSource(t *testing.T) {
	t.Parallel()
	h, repo := projectHarness(t)
	src := skillSource(t, "notes", "one")
	writeFiles(t, src, map[string]string{".git": "gitdir: elsewhere\n"})
	h.ok("skills", "add", src)
	if _, err := os.Lstat(filepath.Join(repo, ".agents", "skills", "notes", ".git")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the source's .git file was copied: %v", err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "skills")
	if out := h.ok("skills", "remove", "notes"); !strings.Contains(out, "notes,removed") {
		t.Fatalf("remove = %q", out)
	}
}

func TestSkillsKeepASkillFolderThatHoldsARepository(t *testing.T) {
	t.Parallel()
	h, repo, src := projectSkill(t)
	dir := filepath.Join(repo, ".agents", "skills", "notes")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "s")
	gitIn(t, repo, "rm", "-q", "-r", "--cached", ".agents/skills/notes")
	gitIn(t, repo, "add", ".agents/skills/notes")
	gitIn(t, repo, "commit", "-q", "-m", "submodule")
	writeFiles(t, dir, map[string]string{"mine.md": "work\n"})
	gitIn(t, dir, "add", "mine.md")
	if err := os.Remove(filepath.Join(dir, "mine.md")); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, src, skillFiles("notes", "two"))
	for _, verb := range []string{"update", "remove"} {
		out, errOut, code := h.run("skills", verb, "notes")
		if code != 3 || !strings.Contains(out, "notes,refused") || !strings.Contains(out, "holds a git repository") {
			t.Fatalf("%s: code=%d out=%q stderr=%q", verb, code, out, errOut)
		}
	}
	if got := gitIn(t, dir, "diff", "--cached", "--name-only"); got != "mine.md" {
		t.Fatalf("the index of the skill's repository = %q", got)
	}
}
