package cli_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestProjectAddRefusesARepositoryItCannotRead(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	repo := gitRepo(t)
	f, err := os.OpenFile(filepath.Join(repo, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("[[broken\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("project", "add", "app", repo); code != 1 || !strings.Contains(errOut, "bad config line") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if list := h.ok("project", "list"); strings.Contains(list, "app") {
		t.Fatalf("a refused project was registered: %q", list)
	}
}

func TestProjectAddRecordsTheSettingsItFinds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	repo := gitRepo(t)
	gitIn(t, repo, "config", "core.sshCommand", "ssh -i key")
	h.ok("project", "add", "app", repo)
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	app, err := st.Project(context.Background(), "app")
	if err != nil || !strings.HasPrefix(app.Settings, "v1\n") || !strings.HasSuffix(app.Settings, " core.sshcommand\n") {
		t.Fatalf("app = %+v, %v", app, err)
	}
}

func TestProjectAddRefusesAFolderThatIsNoRepository(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	plain := t.TempDir()
	file := filepath.Join(plain, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	missing := filepath.Join(empty, "gone")
	unborn := t.TempDir()
	gitIn(t, unborn, "init", "-q")
	for _, tc := range []struct{ path, want string }{
		{missing, "folder " + missing + " does not exist"},
		{file, file + " is not a folder"},
		{plain, plain + " is not a git repository"},
		{empty, "folder " + empty + " is empty: no git repository is in it, or its disk is not mounted"},
		{unborn, unborn + " is a git repository without a commit"},
	} {
		if _, errOut, code := h.run("project", "add", "app", tc.path); code != 2 || !strings.Contains(errOut, tc.want) {
			t.Errorf("add %s: code=%d stderr=%q", tc.path, code, errOut)
		}
	}
	if list := h.ok("project", "list"); strings.Contains(list, "app") {
		t.Fatalf("a refused project was registered: %q", list)
	}
}

func TestProjectAddKeepsEveryFolderAWorkerCanStartFrom(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	repo, tmp := gitRepo(t), t.TempDir()
	bare, linked, link, sub := filepath.Join(tmp, "bare.git"), filepath.Join(tmp, "linked"), filepath.Join(tmp, "link"), filepath.Join(repo, "sub")
	gitIn(t, repo, "clone", "-q", "--bare", repo, bare)
	gitIn(t, repo, "worktree", "add", "-q", "-b", "side", linked)
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	unfetched := t.TempDir()
	gitIn(t, unfetched, "init", "-q")
	gitIn(t, unfetched, "remote", "add", "origin", bare)
	dirs := map[string]string{"bare": bare, "linked": linked, "sub": sub, "unfetched": unfetched, "gitdir": filepath.Join(repo, ".git")}
	if os.Symlink(repo, link) == nil {
		dirs["link"] = link
	}
	for name, dir := range dirs {
		if _, errOut, code := h.run("project", "add", name, dir); code != 0 {
			t.Errorf("add %s: code=%d stderr=%q", name, code, errOut)
		}
	}
}

func TestProjectOfAnotherUserReadsAsGitSaysIt(t *testing.T) {
	fx := newDoctorFixture(t)
	repo := gitRepo(t)
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("project", "add", "app", repo)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	for _, dir := range []string{repo, sub} {
		if _, errOut, code := fx.h.run("project", "add", "other", dir); code != 1 || !strings.Contains(errOut, "dubious ownership") || strings.Contains(errOut, "is not a git repository") {
			t.Errorf("add %s: code=%d stderr=%q", dir, code, errOut)
		}
	}
	out, _, _ := fx.h.run("doctor")
	if row := checkRows(t, out)["project app"]; row[0] != "warn" || !strings.Contains(row[1], "dubious ownership") {
		t.Errorf("project app: %q", row)
	}
}

func TestDoctorFailsForAProjectWhoseFolderIsGone(t *testing.T) {
	fx := newDoctorFixture(t)
	repos := map[string]string{"missing": gitRepo(t), "plain": gitRepo(t), "unrecorded": gitRepo(t), "fine": gitRepo(t)}
	for name, repo := range repos {
		fx.write(filepath.Join(repo, "kept.txt"), "")
		fx.h.ok("project", "add", name, repo)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(fx.h.home, "hand.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE project SET settings = '' WHERE name = 'unrecorded'`); err != nil {
		t.Fatal(err)
	}
	fx.removeAll(repos["missing"])
	fx.removeAll(filepath.Join(repos["plain"], ".git"))
	fx.removeAll(repos["unrecorded"])
	out, _, code := fx.h.run("doctor")
	rows := checkRows(t, out)
	for name, want := range map[string]string{"missing": "does not exist", "plain": "is not a git repository", "unrecorded": "does not exist"} {
		row := rows["project "+name]
		if fix := strings.ReplaceAll(row[1], `\\`, `\`); row[0] != "fail" || !strings.Contains(fix, repos[name]) || !strings.Contains(fix, want) {
			t.Errorf("project %s: %q", name, row)
		}
	}
	if rows["project fine"][0] != "ok" || code != 1 {
		t.Errorf("project fine: %q, code=%d", rows["project fine"], code)
	}
}

func TestDoctorFailsForALinkedWorktreeWhoseRepositoryMoved(t *testing.T) {
	fx := newDoctorFixture(t)
	main := gitRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, main, "worktree", "add", "-q", linked, "-b", "side")
	fx.h.ok("project", "add", "linked", linked)
	if err := os.Rename(main, main+"-moved"); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := fx.h.run("project", "add", "other", linked); code != 2 || !strings.Contains(errOut, "is not a git repository") || !strings.Contains(errOut, linked) {
		t.Errorf("add linked worktree: code=%d stderr=%q", code, errOut)
	}
	out, _, code := fx.h.run("doctor")
	row := checkRows(t, out)["project linked"]
	if fix := strings.ReplaceAll(row[1], `\\`, `\`); row[0] != "fail" || !strings.Contains(fix, linked) || !strings.Contains(fix, "is not a git repository") || code != 1 {
		t.Errorf("project linked: %q, code=%d", row, code)
	}
}
