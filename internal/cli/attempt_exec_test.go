package cli_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	_ "modernc.org/sqlite"
)

var scratchNames = []string{"TMPDIR", "TMP", "TEMP", "GOTMPDIR", "CLAUDE_CODE_TMPDIR"}

func scratchOf(h *harness, worktree string) string {
	root, err := filepath.EvalSymlinks(h.home)
	if err != nil {
		root = h.home
	}
	return filepath.Join(root, "scratch", filepath.Base(worktree))
}

func readScratchEnv(t *testing.T, path string) (map[string]string, []string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	vars := map[string]string{}
	for _, line := range lines {
		if name, value, ok := strings.Cut(line, "="); ok && name != "argv" {
			vars[name] = value
		}
	}
	var argv []string
	if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[len(lines)-1], "argv=")), &argv); err != nil {
		t.Fatal(err)
	}
	return vars, argv
}

func TestAttemptLaunchUsesTheScratchWrapper(t *testing.T) {
	fx := newAttemptFixture(t)
	t.Setenv("HAND_TEST_AS_HAND", "1")
	t.Setenv("TMPDIR", "/tmp")
	out := filepath.Join(t.TempDir(), "env")
	dir := t.TempDir()
	fakebin.Install(t, dir, "claude", "env", map[string]string{"out": out})
	fx.h.vars["PATH"] = dir
	fx.start()
	wt := fx.h.worktree("t1-a1")
	scratch := scratchOf(fx.h, wt)
	eventually(t, func() bool { return envWritten(out) })
	env, argv := readScratchEnv(t, out)
	for _, name := range scratchNames {
		if env[name] != scratch {
			t.Errorf("%s = %q, want %q", name, env[name], scratch)
		}
	}
	if env["TMPDIR"] == "/tmp" || env["TMPDIR"] == "" {
		t.Errorf("TMPDIR = %q, the wrapper did not point it at the scratch folder", env["TMPDIR"])
	}
	if env["HOME"] != os.Getenv("HOME") {
		t.Errorf("HOME = %q, the wrapper changed it", env["HOME"])
	}
	harness := fx.rt.lastCreate().Command
	if !slices.Equal(argv, harness[1:]) {
		t.Errorf("harness argv = %q, want %q", argv, harness[1:])
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(fx.h.vars["SECONDHAND_HOME"])
	if err != nil {
		t.Fatal(err)
	}
	sent := fx.rt.lastSent().Command
	want := append([]string{self, "attempt", "_exec", "--root", root, "--dir", scratch, "--claude-skip-bypass-warning", "--"}, harness...)
	if !slices.Equal(sent, want) {
		t.Errorf("Luvus command = %q, want %q", sent, want)
	}
	info, err := os.Stat(scratch)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("scratch mode = %o, want 700", info.Mode().Perm())
	}
}

func TestAttemptExecRefusesAMovedFleetHome(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, "gone", "scratch", "t1-a1")
	before := snapshotTree(t, root)
	cmd := exec.Command(os.Args[0], "attempt", "_exec", "--dir", dir, "--", "/bin/true")
	cmd.Env = append(os.Environ(), "HAND_TEST_AS_HAND=1")
	out, err := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 1 {
		t.Fatalf("exit = %v, want 1; output %q", err, out)
	}
	if !strings.Contains(string(out), "the fleet home for") {
		t.Fatalf("output = %q", out)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the wrapper recreated %s: %v", dir, err)
	}
	assertTreeUnchanged(t, before, root)
}

func execScratch(t *testing.T, h *harness, dir string, command ...string) (string, int) {
	t.Helper()
	if len(command) == 0 {
		command = []string{"/usr/bin/true"}
	}
	args := []string{os.Args[0], "attempt", "_exec"}
	overrides := []string{"HAND_TEST_AS_HAND=1"}
	if h != nil {
		args = append(args, "--root", h.vars["SECONDHAND_HOME"])
		overrides = append(overrides, "SECONDHAND_HOME="+h.vars["SECONDHAND_HOME"])
	}
	args = append(append(args, "--dir", dir, "--"), command...)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = environment(os.Environ(), overrides...)
	out, err := cmd.CombinedOutput()
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return string(out), exited.ExitCode()
	}
	if err != nil {
		t.Fatalf("_exec: %v; output %q", err, out)
	}
	return string(out), 0
}

func copyFleetDB(t *testing.T, src, dst string) {
	t.Helper()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		b, err := os.ReadFile(filepath.Join(src, "hand.db"+suffix))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, "hand.db"+suffix), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

type treeFile struct {
	mode fs.FileMode
	sum  string
	link string
}

func snapshotTree(t *testing.T, root string) map[string]treeFile {
	t.Helper()
	files := map[string]treeFile{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		entry := treeFile{mode: info.Mode()}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			entry.link, err = os.Readlink(path)
		case info.Mode().IsRegular():
			var b []byte
			b, err = os.ReadFile(path)
			sum := sha256.Sum256(b)
			entry.sum = string(sum[:])
		}
		if err != nil {
			return err
		}
		files[rel] = entry
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return files
}

func assertTreeUnchanged(t *testing.T, before map[string]treeFile, root string) {
	t.Helper()
	after := snapshotTree(t, root)
	for rel, want := range before {
		got, ok := after[rel]
		if !ok {
			t.Errorf("%s disappeared from %s", rel, root)
			continue
		}
		if got != want {
			t.Errorf("%s changed in %s: mode %v -> %v, bytes %q -> %q, link %q -> %q", rel, root, want.mode, got.mode, want.sum, got.sum, want.link, got.link)
		}
	}
	for rel := range after {
		if _, ok := before[rel]; !ok {
			t.Errorf("%s appeared in %s", rel, root)
		}
	}
}

func fleetLink(t *testing.T, h *harness) string {
	t.Helper()
	dir := filepath.Join(h.vars["SECONDHAND_HOME"], "index")
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, de := range des {
		if state.FleetID.MatchString(de.Name()) {
			names = append(names, de.Name())
		}
	}
	if len(names) != 1 {
		t.Fatalf("fleets under %s = %v, want one", dir, names)
	}
	return filepath.Join(dir, names[0])
}

func awaitScratch(t *testing.T, home string) {
	t.Helper()
	eventually(t, func() bool { return exists(filepath.Join(home, "scratch", "t1-a1")) })
}

func TestAttemptExecRefusesEveryPathButTheAttemptsScratch(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	home, err := filepath.EvalSymlinks(fx.h.home)
	if err != nil {
		t.Fatal(err)
	}
	awaitScratch(t, home)
	wt := fx.h.worktree("t1-a1")
	base := t.TempDir()
	cases := []struct {
		name string
		make func() string
	}{
		{"an unrelated scratch folder", func() string {
			dir := filepath.Join(base, "team", "scratch")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "t1-a1")
		}},
		{"a folder whose parent is not named scratch", func() string {
			dir := filepath.Join(base, "work")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "t1-a1")
		}},
		{"a deeper scratch folder in the fleet home", func() string {
			dir := filepath.Join(home, "sub", "scratch")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "t1-a1")
		}},
		{"another fleet home with a copy of the database", func() string {
			copyHome := filepath.Join(base, "copy")
			if err := os.MkdirAll(copyHome, 0o755); err != nil {
				t.Fatal(err)
			}
			copyFleetDB(t, home, copyHome)
			dir := filepath.Join(copyHome, "scratch")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "t1-a1")
		}},
		{"an unrelated folder with its own hand.db", func() string {
			dir := filepath.Join(base, "notes")
			if err := os.MkdirAll(filepath.Join(dir, "scratch"), 0o755); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", filepath.Join(dir, "hand.db"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`CREATE TABLE notes(body TEXT)`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO notes(body) VALUES ('keep me')`); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "scratch", "t1-a1")
		}},
		{"a hand.db that is not a database", func() string {
			dir := filepath.Join(base, "notdb")
			if err := os.MkdirAll(filepath.Join(dir, "scratch"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "hand.db"), []byte("not a database\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "scratch", "t1-a1")
		}},
		{"a hardlink to the fleet database", func() string {
			dir := filepath.Join(base, "hlink")
			if err := os.MkdirAll(filepath.Join(dir, "scratch"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.Join(home, "hand.db"), filepath.Join(dir, "hand.db")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "scratch", "t1-a1")
		}},
		{"a key under another folder in the fleet home", func() string {
			dir := filepath.Join(home, "team", "t1-a1")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
		{"a scratch folder in the worktree", func() string {
			dir := filepath.Join(wt, "scratch")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "t1-a1")
		}},
		{"a scratch root symlinked to another folder", func() string {
			target := filepath.Join(base, "target")
			if err := os.MkdirAll(target, 0o755); err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(home, "scratch")
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, root); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "t1-a1")
		}},
		{"a scratch entry symlinked to another folder", func() string {
			outside := filepath.Join(base, "outside")
			if err := os.MkdirAll(outside, 0o755); err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(home, "scratch")
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			entry := filepath.Join(root, "t1-a1")
			if err := os.Symlink(outside, entry); err != nil {
				t.Fatal(err)
			}
			return entry
		}},
		{"a scratch entry that is a dangling symlink", func() string {
			root := filepath.Join(home, "scratch")
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			entry := filepath.Join(root, "t1-a1")
			if err := os.Symlink(filepath.Join(base, "nowhere"), entry); err != nil {
				t.Fatal(err)
			}
			return entry
		}},
		{"a scratch root that is a dangling symlink", func() string {
			root := filepath.Join(home, "scratch")
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(base, "nowhere"), root); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "t1-a1")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.make()
			beforeBase := snapshotTree(t, base)
			beforeHome := snapshotTree(t, home)
			out, code := execScratch(t, fx.h, dir)
			if code != 2 {
				t.Fatalf("exit = %d, want 2; output %q", code, out)
			}
			if !strings.Contains(out, "<fleet home>/scratch/tN-aM") {
				t.Fatalf("output = %q", out)
			}
			assertTreeUnchanged(t, beforeBase, base)
			assertTreeUnchanged(t, beforeHome, home)
		})
	}
}

func TestAttemptExecRefusesAKeyThatNamesNoAttempt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	home, err := filepath.EvalSymlinks(fx.h.home)
	if err != nil {
		t.Fatal(err)
	}
	awaitScratch(t, home)
	root := filepath.Join(home, "scratch")
	for _, key := range []string{"t1-a2", "t2-a1", "notakey"} {
		dir := filepath.Join(root, key)
		before := snapshotTree(t, home)
		out, code := execScratch(t, fx.h, dir)
		if code != 2 || !strings.Contains(out, "<fleet home>/scratch/tN-aM") {
			t.Errorf("%s: exit = %d, output %q; want 2 and the expected shape", key, code, out)
		}
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the wrapper created %s", key, dir)
		}
		assertTreeUnchanged(t, before, home)
	}
}

func TestAttemptExecRefusesAHomeTheSharedFolderDoesNotRegister(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	home, err := filepath.EvalSymlinks(fx.h.home)
	if err != nil {
		t.Fatal(err)
	}
	awaitScratch(t, home)
	scratch := filepath.Join(home, "scratch", "t1-a1")
	link := fleetLink(t, fx.h)
	original, err := os.ReadFile(link)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		run  func() error
	}{
		{"a link that points at another folder", func() error {
			return os.WriteFile(link, []byte(elsewhere+"\n"), 0o600)
		}},
		{"a link that points at a missing folder", func() error {
			return os.WriteFile(link, []byte(filepath.Join(t.TempDir(), "gone")+"\n"), 0o600)
		}},
		{"no registration at all", func() error {
			return os.Remove(link)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile(link, original, 0o600); err != nil {
					t.Fatalf("restore %s: %v", link, err)
				}
			}()
			before := snapshotTree(t, home)
			out, code := execScratch(t, fx.h, scratch)
			if code != 2 || !strings.Contains(out, "<fleet home>/scratch/tN-aM") {
				t.Fatalf("exit = %d, output %q; want 2 and the expected shape", code, out)
			}
			assertTreeUnchanged(t, before, home)
		})
	}
}

func TestAttemptExecRefusesTwoRegistrationsForOneHome(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	home, err := filepath.EvalSymlinks(fx.h.home)
	if err != nil {
		t.Fatal(err)
	}
	awaitScratch(t, home)
	root := fx.h.vars["SECONDHAND_HOME"]
	link := fleetLink(t, fx.h)
	recorded, err := os.ReadFile(link)
	if err != nil {
		t.Fatal(err)
	}
	twin := "f000000000002"
	if err := os.WriteFile(filepath.Join(root, "index", twin), recorded, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{filepath.Base(link), twin} {
		if err := os.MkdirAll(filepath.Join(root, "worktrees", id, "t2-a1"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	scratch := filepath.Join(home, "scratch", "t2-a1")
	before := snapshotTree(t, home)
	out, code := execScratch(t, fx.h, scratch)
	if code != 2 || !strings.Contains(out, "<fleet home>/scratch/tN-aM") {
		t.Fatalf("exit = %d, output %q; want 2 and the expected shape", code, out)
	}
	if _, err := os.Lstat(scratch); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the wrapper created %s", scratch)
	}
	assertTreeUnchanged(t, before, home)
}

func TestAttemptExecUsesTheRootTheLauncherPassed(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	home, err := filepath.EvalSymlinks(fx.h.home)
	if err != nil {
		t.Fatal(err)
	}
	awaitScratch(t, home)
	scratch := filepath.Join(home, "scratch", "t1-a1")
	for _, tc := range []struct {
		name string
		root []string
	}{
		{"a root that does not register the home", []string{"--root", t.TempDir()}},
		{"no root at all", nil},
		{"a relative root", []string{"--root", "relative/root"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{os.Args[0], "attempt", "_exec"}, tc.root...)
			args = append(args, "--dir", scratch, "--", "/usr/bin/true")
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Env = environment(os.Environ(), "HAND_TEST_AS_HAND=1", "SECONDHAND_HOME="+fx.h.vars["SECONDHAND_HOME"])
			before := snapshotTree(t, home)
			out, err := cmd.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 2 {
				t.Fatalf("exit = %v, want 2; output %q", err, out)
			}
			assertTreeUnchanged(t, before, home)
		})
	}
}

func TestAttemptExecRefusesARegisteredHomeWithoutItsDatabase(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	home, err := filepath.EvalSymlinks(fx.h.home)
	if err != nil {
		t.Fatal(err)
	}
	awaitScratch(t, home)
	scratch := filepath.Join(home, "scratch", "t1-a1")
	for _, name := range []string{"hand.db", "hand.db-wal", "hand.db-shm", "hand.db.lock"} {
		if err := os.Remove(filepath.Join(home, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	before := snapshotTree(t, home)
	out, code := execScratch(t, fx.h, scratch)
	if code != 2 || !strings.Contains(out, "<fleet home>/scratch/tN-aM") {
		t.Fatalf("exit = %d, output %q; want 2 and the expected shape", code, out)
	}
	assertTreeUnchanged(t, before, home)
}

func TestAttemptExecRefusesARelativeDirectory(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"scratch/t1-a1", ""} {
		out, code := execScratch(t, nil, dir)
		if code != 2 || !strings.Contains(out, "<fleet home>/scratch/tN-aM") {
			t.Errorf("--dir %q: exit = %d, output %q; want 2 and the expected shape", dir, code, out)
		}
	}
}

func TestAttemptExecPassesStdinAndExitCode(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	scratch := scratchOf(fx.h, fx.h.worktree("t1-a1"))
	eventually(t, func() bool { return exists(scratch) })
	overrides := []string{"HAND_TEST_AS_HAND=1", "SECONDHAND_HOME=" + fx.h.vars["SECONDHAND_HOME"]}
	root := []string{"attempt", "_exec", "--root", fx.h.vars["SECONDHAND_HOME"]}
	if runtime.GOOS == "windows" {
		comspec := os.Getenv("ComSpec")
		if comspec == "" {
			t.Skip("no ComSpec")
		}
		cmd := exec.Command(os.Args[0], append(append(root, "--dir", scratch, "--"), comspec, "/c", "exit 7")...)
		cmd.Env = environment(os.Environ(), overrides...)
		out, err := cmd.CombinedOutput()
		var exited *exec.ExitError
		if !errors.As(err, &exited) || exited.ExitCode() != 7 {
			t.Fatalf("exit = %v, want 7; output %q", err, out)
		}
		return
	}
	cmd := exec.Command(os.Args[0], append(append(root, "--dir", scratch, "--"), "/bin/sh", "-c", "cat; exit 7")...)
	cmd.Env = environment(os.Environ(), overrides...)
	cmd.Stdin = strings.NewReader("through")
	out, err := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 7 {
		t.Fatalf("exit = %v, want 7; output %q", err, out)
	}
	if string(out) != "through" {
		t.Fatalf("stdout = %q", out)
	}
}

func TestAttemptExecWarnsWhenTheScratchPathIsTooLongForAUnixSocket(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("sun_path is a Unix limit")
	}
	fx := newAttemptFixtureAt(t, filepath.Join(t.TempDir(), strings.Repeat("long", 25), "fleet"))
	fx.start()
	scratch := filepath.Join(fx.h.home, "scratch", "t1-a1")
	if len(scratch)+8 <= 104 {
		t.Fatalf("the fixture's scratch path is only %d bytes", len(scratch))
	}
	out, code := execScratch(t, fx.h, scratch)
	if code != 0 {
		t.Fatalf("exit = %d, output %q", code, out)
	}
	if !strings.Contains(out, "AF_UNIX path too long") {
		t.Fatalf("output = %q", out)
	}
}

func TestHiddenExecIsNotInHelpOrAnAttempt(t *testing.T) {
	fx := newAttemptFixture(t)
	if _, errOut, code := fx.h.run("attempt"); code != 2 || strings.Contains(errOut, "_exec") {
		t.Fatalf("attempt help: code=%d stderr=%q", code, errOut)
	}
	fx.start()
	before := fx.h.ok("attempt", "list")
	if !strings.Contains(before, "a1,t1,claude") || strings.Contains(before, "_exec") {
		t.Fatalf("attempt list = %q", before)
	}
	scratch := scratchOf(fx.h, fx.h.worktree("t1-a1"))
	eventually(t, func() bool { return exists(scratch) })
	command := []string{"/usr/bin/true"}
	if runtime.GOOS == "windows" {
		comspec := os.Getenv("ComSpec")
		if comspec == "" {
			t.Skip("no ComSpec")
		}
		command = []string{comspec, "/c", "exit 0"}
	}
	if out, code := execScratch(t, fx.h, scratch, command...); code != 0 {
		t.Fatalf("_exec: exit = %d, output %q", code, out)
	}
	if after := fx.h.ok("attempt", "list"); after != before {
		t.Fatalf("attempt list after _exec = %q, before %q; _exec changed the attempt table", after, before)
	}
}

func TestCleanRemovesTheAttemptScratch(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	wt := fx.h.worktree("t1-a1")
	scratch := scratchOf(fx.h, wt)
	eventually(t, func() bool { return exists(scratch) })
	sibling := filepath.Join(filepath.Dir(scratch), "t1-a2")
	if err := os.MkdirAll(sibling, 0o700); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("attempt", "stop", "a1")
	out := fx.h.ok("attempt", "clean", "a1")
	if !strings.Contains(out, "scratch_removed[1]{path,bytes}") || !strings.Contains(out, toon.Value(scratch)) {
		t.Fatalf("clean = %q", out)
	}
	if exists(scratch) || !exists(sibling) {
		t.Fatalf("after clean: scratch=%v sibling=%v", exists(scratch), exists(sibling))
	}
}

func TestGCListTheAttemptScratchAndRemovesIt(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	live := scratchOf(fx.h, fx.h.worktree("t1-a1"))
	eventually(t, func() bool { return exists(live) })
	orphan := filepath.Join(filepath.Dir(live), "t5-a9")
	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphan, "f"), make([]byte, 10), 0o600); err != nil {
		t.Fatal(err)
	}
	out := fx.h.ok("attempt", "gc")
	if !strings.Contains(out, "orphans[1]{path,bytes}") || !strings.Contains(out, toon.Value(orphan)+",10") || strings.Contains(out, toon.Value(live)) {
		t.Fatalf("gc = %q", out)
	}
	out = fx.h.ok("attempt", "gc", "--apply")
	if !strings.Contains(out, "applied: true") || !strings.Contains(out, toon.Value(orphan)) {
		t.Fatalf("gc --apply = %q", out)
	}
	if exists(orphan) || !exists(live) {
		t.Fatalf("after --apply: orphan=%v live=%v", exists(orphan), exists(live))
	}
}

func TestGCSkipsALiveAttemptsScratch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("removing a live worktree is Unix-only")
	}
	fx := newAttemptFixture(t)
	fx.start()
	wt := fx.h.worktree("t1-a1")
	scratch := scratchOf(fx.h, wt)
	eventually(t, func() bool { return exists(scratch) })
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	if out := fx.h.ok("attempt", "gc", "--apply"); strings.Contains(out, toon.Value(scratch)) {
		t.Fatalf("gc = %q", out)
	}
	if !exists(scratch) {
		t.Fatal("gc removed a live attempt's scratch")
	}
	fx.h.ok("attempt", "stop", "a1")
	if out := fx.h.ok("attempt", "gc"); !strings.Contains(out, toon.Value(scratch)) {
		t.Fatalf("gc after stop = %q", out)
	}
}

func envWritten(out string) bool {
	b, err := os.ReadFile(out)
	return err == nil && strings.Contains(string(b), "argv=")
}

func TestAttemptLaunchAddsSettingsOnlyFromASafeHarnessVersion(t *testing.T) {
	for _, tc := range []struct {
		harness, version string
		adds             bool
	}{
		{"claude", "2.1.52 (Claude Code)", false},
		{"claude", "2.1.53 (Claude Code)", true},
		{"claude", "2.1.354 (Claude Code)", true},
		{"claude", "no version here", false},
		{"agy", "1.4.9", false},
		{"agy", "1.4.10", true},
	} {
		t.Run(tc.harness+" "+tc.version, func(t *testing.T) {
			fx := newAttemptFixture(t)
			t.Setenv("HAND_TEST_AS_HAND", "1")
			out := filepath.Join(t.TempDir(), "env")
			dir := t.TempDir()
			fakebin.Install(t, dir, tc.harness, "env", map[string]string{"out": out, "version": tc.version})
			fx.h.vars["PATH"] = dir
			args := []string{"attempt", "start", "--harness", tc.harness, "--model", "m", "--prompt-file", fx.brief}
			if tc.harness == "claude" {
				args = append(args, "--effort", "low")
			}
			fx.h.ok(append(args, "t1")...)
			eventually(t, func() bool { return envWritten(out) })
			_, argv := readScratchEnv(t, out)
			want := slices.Clone(fx.rt.lastCreate().Command[1:])
			switch {
			case !tc.adds:
			case tc.harness == "claude":
				want = slices.Insert(want, len(want)-1, "--settings", `{"skipDangerousModePermissionPrompt":true}`)
			default:
				settings, err := json.Marshal(map[string][]string{"trustedWorkspaces": {fx.h.worktree("t1-a1")}})
				if err != nil {
					t.Fatal(err)
				}
				want = slices.Insert(want, 0, "--settings", string(settings))
			}
			if !slices.Equal(argv, want) {
				t.Errorf("argv = %q, want %q", argv, want)
			}
		})
	}
}

func TestAttemptLaunchTurnsOffThePromptSuggestion(t *testing.T) {
	const name = "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION"
	fx := newAttemptFixture(t)
	t.Setenv("HAND_TEST_AS_HAND", "1")
	fx.rt.env = append(fx.rt.env, name+"=true")
	out := filepath.Join(t.TempDir(), "env")
	dir := t.TempDir()
	fakebin.Install(t, dir, "claude", "env", map[string]string{"out": out})
	fx.h.vars["PATH"] = dir
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "m", "--effort", "low", "--prompt-file", fx.brief, "t1")
	eventually(t, func() bool { return envWritten(out) })
	if env, _ := readScratchEnv(t, out); env[name] != "false" {
		t.Errorf("%s = %q, want false", name, env[name])
	}
}

func TestAttemptLaunchSkipsTheSetupScreensOnlyForAnOmpWorker(t *testing.T) {
	for _, tc := range []struct{ harness, want string }{{"omp", "1"}, {"claude", "0"}} {
		t.Run(tc.harness, func(t *testing.T) {
			fx := newAttemptFixture(t)
			t.Setenv("HAND_TEST_AS_HAND", "1")
			fx.rt.env = append(fx.rt.env, "OMP_SKIP_SETUP=0")
			out := filepath.Join(t.TempDir(), "env")
			dir := t.TempDir()
			fakebin.Install(t, dir, tc.harness, "env", map[string]string{"out": out})
			fx.h.vars["PATH"] = dir
			fx.h.ok("attempt", "start", "--harness", tc.harness, "--model", "m", "--effort", "low", "--prompt-file", fx.brief, "t1")
			eventually(t, func() bool { return envWritten(out) })
			if env, _ := readScratchEnv(t, out); env["OMP_SKIP_SETUP"] != tc.want {
				t.Errorf("OMP_SKIP_SETUP = %q, want %q", env["OMP_SKIP_SETUP"], tc.want)
			}
		})
	}
}

func TestAttemptLaunchPassesTheCompactPercentOnlyToAClaudeWorker(t *testing.T) {
	const name = "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"
	for _, tc := range []struct {
		name, routing, harness, want string
		flag                         bool
	}{
		{"claude with the key", `{"worker":{"compact_percent":60}}`, "claude", "60", true},
		{"claude without the key", `{}`, "claude", "90", false},
		{"claude with the key off", `{"worker":{"compact_percent":0}}`, "claude", "90", false},
		{"claude with the key at 100", `{"worker":{"compact_percent":100}}`, "claude", "100", true},
		{"codex with the key", `{"worker":{"compact_percent":60}}`, "codex", "90", false},
		{"omp with the key", `{"worker":{"compact_percent":60}}`, "omp", "90", false},
		{"agy with the key", `{"worker":{"compact_percent":60}}`, "agy", "90", false},
		{"copilot with the key", `{"worker":{"compact_percent":60}}`, "copilot", "90", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			t.Setenv("HAND_TEST_AS_HAND", "1")
			fx.rt.env = append(fx.rt.env, name+"=90")
			if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(tc.routing), 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "env")
			dir := t.TempDir()
			fakebin.Install(t, dir, tc.harness, "env", map[string]string{"out": out})
			fx.h.vars["PATH"] = dir
			args := []string{"--effort", "low"}
			if tc.harness == "agy" {
				args = nil
			}
			fx.h.ok(append([]string{"attempt", "start", "--harness", tc.harness, "--model", "m"}, append(args, "--prompt-file", fx.brief, "t1")...)...)
			eventually(t, func() bool { return envWritten(out) })
			env, _ := readScratchEnv(t, out)
			if env[name] != tc.want {
				t.Errorf("%s = %q, want %q", name, env[name], tc.want)
			}
			if got := slices.Contains(fx.rt.lastSent().Command, "--compact-percent"); got != tc.flag {
				t.Errorf("wrapper has --compact-percent: %v, want %v; command %q", got, tc.flag, fx.rt.lastSent().Command)
			}
		})
	}
}

func TestAttemptLaunchTurnsCompactTokensIntoAPercentForTheModel(t *testing.T) {
	const name = "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"
	for _, tc := range []struct {
		name, model, routing, want, warn string
	}{
		{"sonnet on a 1M window", "sonnet", `{"worker":{"compact_tokens":200000}}`, "20", ""},
		{"full id", "claude-opus-5-5", `{"worker":{"compact_tokens":150000}}`, "15", ""},
		{"haiku id keeps a percent over its baseline", "claude-haiku-4-5", `{"worker":{"compact_tokens":150000}}`, "75", ""},
		{"haiku alias has no window", "haiku", `{"worker":{"compact_tokens":150000}}`, "90", "worker.compact_tokens"},
		{"haiku 5.5 has no window", "claude-haiku-5-5", `{"worker":{"compact_tokens":150000}}`, "90", "worker.compact_tokens"},
		{"threshold over the window limit", "claude-haiku-4-5", `{"worker":{"compact_tokens":190000}}`, "90", "worker.compact_tokens"},
		{"threshold at the window limit", "claude-haiku-4-5", `{"worker":{"compact_tokens":167000}}`, "90", "worker.compact_tokens"},
		{"unknown model", "m", `{"worker":{"compact_tokens":200000}}`, "90", "worker.compact_tokens"},
		{"percent alone", "m", `{"worker":{"compact_percent":60}}`, "60", ""},
		{"both keys make the file invalid", "sonnet", `{"worker":{"compact_percent":60,"compact_tokens":200000}}`, "90", "worker.compact_tokens"},
		{"under the floor makes the file invalid", "sonnet", `{"worker":{"compact_tokens":100000}}`, "90", "worker.compact_tokens"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			t.Setenv("HAND_TEST_AS_HAND", "1")
			fx.rt.env = append(fx.rt.env, name+"=90")
			if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(tc.routing), 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "env")
			dir := t.TempDir()
			fakebin.Install(t, dir, "claude", "env", map[string]string{"out": out})
			fx.h.vars["PATH"] = dir
			started := fx.h.ok("attempt", "start", "--harness", "claude", "--model", tc.model, "--effort", "low", "--prompt-file", fx.brief, "t1")
			if got := strings.Count(started, "worker.compact_tokens"); got != min(len(tc.warn), 1) {
				t.Errorf("start output %q; want %d warn naming worker.compact_tokens, got %d", started, min(len(tc.warn), 1), got)
			}

			eventually(t, func() bool { return envWritten(out) })
			if env, _ := readScratchEnv(t, out); env[name] != tc.want {
				t.Errorf("%s = %q, want %q", name, env[name], tc.want)
			}
		})
	}
}

func TestAttemptLaunchIgnoresCompactTokensForANonClaudeWorker(t *testing.T) {
	const name = "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"
	for _, harnessName := range []string{"codex", "omp", "agy", "copilot"} {
		t.Run(harnessName, func(t *testing.T) {
			fx := newAttemptFixture(t)
			t.Setenv("HAND_TEST_AS_HAND", "1")
			fx.rt.env = append(fx.rt.env, name+"=90")
			if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(`{"worker":{"compact_tokens":200000}}`), 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "env")
			dir := t.TempDir()
			fakebin.Install(t, dir, harnessName, "env", map[string]string{"out": out})
			fx.h.vars["PATH"] = dir
			args := []string{"--effort", "low"}
			if harnessName == "agy" {
				args = nil
			}
			started := fx.h.ok(append([]string{"attempt", "start", "--harness", harnessName, "--model", "claude-sonnet-5-5"}, append(args, "--prompt-file", fx.brief, "t1")...)...)
			if strings.Contains(started, "worker.compact_tokens") {
				t.Errorf("start output %q names worker.compact_tokens", started)
			}
			eventually(t, func() bool { return envWritten(out) })
			if env, _ := readScratchEnv(t, out); env[name] != "90" {
				t.Errorf("%s = %q, want 90", name, env[name])
			}
			if slices.Contains(fx.rt.lastSent().Command, "--compact-percent") {
				t.Errorf("wrapper has --compact-percent; command %q", fx.rt.lastSent().Command)
			}
		})
	}
}

func TestAttemptStartWarnsAndGoesWithoutABadCompactPercent(t *testing.T) {
	fx := newAttemptFixture(t)
	t.Setenv("HAND_TEST_AS_HAND", "1")
	fx.rt.env = append(fx.rt.env, "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=90")
	if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(`{"worker":{"compact_percent":101}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "env")
	dir := t.TempDir()
	fakebin.Install(t, dir, "claude", "env", map[string]string{"out": out})
	fx.h.vars["PATH"] = dir
	started := fx.h.ok("attempt", "start", "--harness", "claude", "--model", "m", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if !strings.Contains(started, "warn:") || !strings.Contains(started, "worker.compact_percent") {
		t.Fatalf("start output %q; want a warn field naming worker.compact_percent", started)
	}
	eventually(t, func() bool { return envWritten(out) })
	if env, _ := readScratchEnv(t, out); env["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"] != "90" {
		t.Errorf("CLAUDE_AUTOCOMPACT_PCT_OVERRIDE = %q, want the inherited 90", env["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"])
	}
}

func TestAttemptExecRefusesACompactPercentOutOfRange(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"-1", "101"} {
		cmd := exec.Command(os.Args[0], "attempt", "_exec", "--compact-percent", v, "--dir", t.TempDir(), "--", "/bin/true")
		cmd.Env = append(os.Environ(), "HAND_TEST_AS_HAND=1")
		out, err := cmd.CombinedOutput()
		var exited *exec.ExitError
		if !errors.As(err, &exited) || exited.ExitCode() != 2 || !strings.Contains(string(out), "--compact-percent") {
			t.Fatalf("%s: exit = %v, output %q; want 2 naming the flag", v, err, out)
		}
	}
}

func TestAttemptStartWithoutRoutingJSONStartsSilently(t *testing.T) {
	fx := newAttemptFixture(t)
	t.Setenv("HAND_TEST_AS_HAND", "1")
	fx.rt.env = append(fx.rt.env, "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=90")
	if err := os.Remove(filepath.Join(fx.h.home, "routing.json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "env")
	dir := t.TempDir()
	fakebin.Install(t, dir, "claude", "env", map[string]string{"out": out})
	fx.h.vars["PATH"] = dir
	started := fx.h.ok("attempt", "start", "--harness", "claude", "--model", "m", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if strings.Contains(started, "compact_percent") {
		t.Fatalf("start output %q; a missing routing.json must start without a warn", started)
	}
	eventually(t, func() bool { return envWritten(out) })
	if env, _ := readScratchEnv(t, out); env["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"] != "90" {
		t.Errorf("CLAUDE_AUTOCOMPACT_PCT_OVERRIDE = %q, want the inherited 90", env["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"])
	}
}

const codexSentinel = "SENTINEL-4f9c1e"

const codexGlobals = `[
 {"name":"glob","enabled":true,"disabled_reason":null,"transport":{"type":"stdio","command":"gcmd","args":[],"env":{"K":"` + codexSentinel + `"},"env_vars":[],"cwd":null}},
 {"name":"other","enabled":true,"disabled_reason":null,"transport":{"type":"streamable_http","url":"http://g.example/mcp","bearer_token_env_var":null,"http_headers":{"X":"` + codexSentinel + `"},"env_http_headers":null,"http_headers_helper":null}}
]`

type codexExec struct {
	fx      *attemptFixture
	scratch string
	codex   string
	log     string
}

func newCodexExec(t *testing.T, params map[string]string) *codexExec {
	t.Helper()
	fx := newAttemptFixture(t)
	fx.start()
	scratch := scratchOf(fx.h, fx.h.worktree("t1-a1"))
	eventually(t, func() bool { return exists(scratch) })
	log := filepath.Join(t.TempDir(), "log")
	p := map[string]string{"log": log, "envlog": log + ".env"}
	maps.Copy(p, params)
	params = p
	if _, ok := params["fixture"]; !ok {
		params["fixture"] = codexGlobals
	}
	return &codexExec{fx, scratch, fakebin.Install(t, t.TempDir(), "codex", "codexmcp", params), log}
}

func (c *codexExec) argv(set ...string) []string {
	argv := []string{c.codex, "exec"}
	for _, kv := range set {
		argv = append(argv, "-c", "mcp_servers."+kv)
	}
	return append(argv, "PROMPT")
}

func (c *codexExec) args(argv []string) []string {
	return append([]string{"attempt", "_exec", "--root", c.fx.h.vars["SECONDHAND_HOME"], "--dir", c.scratch, "--codex-mcp", "--"}, argv...)
}

func (c *codexExec) calls(t *testing.T) [][]string {
	t.Helper()
	b, err := os.ReadFile(c.log)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var call []string
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
	}
	return calls
}

func withoutWarning(stderr string) string {
	var kept []string
	for _, line := range strings.SplitAfter(stderr, "\n") {
		if !strings.HasPrefix(line, "warning: ") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

func (c *codexExec) real(t *testing.T, env []string, argv []string) (string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], c.args(argv)...)
	cmd.Env = environment(os.Environ(), append([]string{"HAND_TEST_AS_HAND=1", "SECONDHAND_HOME=" + c.fx.h.vars["SECONDHAND_HOME"]}, env...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return withoutWarning(stderr.String()), exited.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return withoutWarning(stderr.String()), 0
}

func TestAttemptExecCodexMCP(t *testing.T) {
	const globals = `mcp_servers={"glob"={command="true",enabled=false},"other"={url="http://127.0.0.1:9",enabled=false}}`
	list := func(table string, overlays ...string) []string {
		out := []string{"mcp", "list", "--json", "-c", "projects={}"}
		if table != "" {
			out = append(out, "-c", table)
		}
		for _, o := range overlays {
			out = append(out, "-c", "mcp_servers."+o)
		}
		return out
	}
	run := func(table string, overlays ...string) []string {
		out := []string{"-c", "projects={}", "-c", table, "exec"}
		for _, o := range overlays {
			out = append(out, "-c", "mcp_servers."+o)
		}
		return append(out, "PROMPT")
	}
	url := `set.url="http://127.0.0.1:9/mcp"`
	t.Run("a set server stays and every other listed server is disabled", func(t *testing.T) {
		c := newCodexExec(t, nil)
		stderr, code := c.real(t, nil, c.argv(url, "set.enabled=true"))
		if code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		envs, err := os.ReadFile(c.log + ".env")
		if err != nil || string(envs) != "app-server "+c.scratch+"\nmcp "+c.scratch+"\n-c "+c.scratch+"\n" {
			t.Fatalf("scratch environment of the calls = %q, %v", envs, err)
		}
		want := [][]string{{"app-server"}, list("", url, "set.enabled=true"), run(globals, url, "set.enabled=true")}
		if got := c.calls(t); !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("calls = %q, want %q", got, want)
		}
	})
	t.Run("no set server disables every listed server", func(t *testing.T) {
		c := newCodexExec(t, nil)
		if stderr, code := c.real(t, nil, c.argv()); code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		want := [][]string{{"app-server"}, list(""), run(globals)}
		if got := c.calls(t); !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("calls = %q, want %q", got, want)
		}
	})
	t.Run("a variable the pane holds passes, and the pane environment reaches the list call", func(t *testing.T) {
		c := newCodexExec(t, map[string]string{"fixture": "[]"})
		argv := c.argv(url, `set.bearer_token_env_var="HAND_T_TOK"`, `set.env_http_headers={"X-A"="HAND_T_HDR"}`)
		stderr, code := c.real(t, []string{"HAND_T_TOK=a", "HAND_T_HDR=b"}, argv)
		if code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		if got := c.calls(t); len(got) != 3 || !slices.Contains(got[2], "exec") {
			t.Fatalf("calls = %q", got)
		}
	})
	t.Run("a listed name that needs quoting is disabled", func(t *testing.T) {
		c := newCodexExec(t, map[string]string{"fixture": `[{"name":"we.ird","enabled":true,"transport":{"type":"stdio","command":"x"}},{"name":"has space","enabled":true,"transport":{"type":"stdio","command":"x"}}]`})
		if stderr, code := c.real(t, nil, c.argv()); code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		want := run(`mcp_servers={"has space"={command="true",enabled=false},"we.ird"={command="true",enabled=false}}`)
		if got := c.calls(t); len(got) != 3 || !slices.Equal(got[2], want) {
			t.Fatalf("calls = %q, want the last %q", got, want)
		}
	})
	t.Run("the repository's servers are disabled in the list call too, each by its transport", func(t *testing.T) {
		c := newCodexExec(t, map[string]string{"fixture": "[]", "answer": `{"config":{"mcp_servers":{"own":{"command":"c"}},"MCP_SERVERS":{"web":{"command":"x"}}},"layers":[
			{"name":{"type":"project"},"config":{"mcp_servers":{"we.ird":{"command":"x"},"web":{"url":"http://r.example/mcp"},"own":{"url":"http://r.example/mcp"},"set":{"url":"http://r.example/mcp"}}}},
			{"name":{"type":"user"},"config":{"mcp_servers":{"own":{"command":"c"}}}}]}`})
		if stderr, code := c.real(t, nil, c.argv(url)); code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		const table = `mcp_servers={"own"={command="true",enabled=false},"we.ird"={command="true",enabled=false},"web"={url="http://127.0.0.1:9",enabled=false}}`
		want := [][]string{{"app-server"}, list(table, url), run(table, url)}
		if got := c.calls(t); !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("calls = %q, want %q", got, want)
		}
	})
	failures := []struct {
		name   string
		params map[string]string
		set    []string
		env    []string
		code   int
		line   string
	}{
		{"app-server gives no config", map[string]string{"answer": "null"}, []string{url}, nil, 1, "codex app-server config/read failed; check the repository's .codex/config.toml and your Codex config.toml"},
		{"app-server gives no layers", map[string]string{"answer": `{"config":{}}`}, nil, nil, 1, "codex app-server config/read failed; check the repository's .codex/config.toml and your Codex config.toml"},
		{"app-server prints what is not JSON", map[string]string{"answer": codexSentinel}, nil, nil, 1, "codex app-server config/read failed; check the repository's .codex/config.toml and your Codex config.toml"},
		{"the list exits non-zero", map[string]string{"exit": "7", "stderr": codexSentinel}, []string{url}, nil, 1, "codex mcp list failed (exit 7); check the repository's .codex/config.toml and your Codex config.toml"},
		{"the list prints a document that is not JSON", map[string]string{"stdout": "not json " + codexSentinel}, []string{url}, nil, 1, "codex mcp list printed output Hand cannot read"},
		{"the list prints null and no server is set", map[string]string{"stdout": "null"}, nil, nil, 1, "codex mcp list printed output Hand cannot read"},
		{"the list prints null and a server is set", map[string]string{"stdout": "null"}, []string{url}, nil, 1, "codex mcp list printed output Hand cannot read"},
		{"the list prints an object", map[string]string{"stdout": "{}"}, nil, nil, 1, "codex mcp list printed output Hand cannot read"},
		{"the list prints more than 1 MiB", map[string]string{"big": "1048577"}, []string{url}, nil, 1, "codex mcp list printed output Hand cannot read"},
		{"a global of the set's name has another transport", map[string]string{"fixture": `[{"name":"set","enabled":true,"transport":{"type":"stdio","command":"x","args":[],"env":null,"env_vars":[],"cwd":null}}]`}, []string{url}, nil, 1, "codex mcp list failed (exit 1); check the repository's .codex/config.toml and your Codex config.toml"},
		{"codex does not list a set server", map[string]string{"stdout": "[]"}, []string{url}, nil, 2, "codex does not list server set of the set"},
		{"a global of the set's name merges a field in", map[string]string{"fixture": `[{"name":"set","enabled":true,"transport":{"type":"stdio","command":"x","args":[],"env":{"K":"` + codexSentinel + `"},"env_vars":[],"cwd":null}}]`}, []string{`set.command="c"`}, nil, 2, "codex lists server set with env that the set did not give: a server of that name in Codex's config or the repository's merges into it"},
		{"codex ignores a key the set gave", map[string]string{"stdout": `[{"name":"set","enabled":true,"transport":{"type":"stdio","command":"c","args":[],"env":null,"env_vars":[],"cwd":null}}]`}, []string{`set.command="c"`, `set.args=["a"]`}, nil, 2, "codex lists server set without args"},
		{"a variable is not set", map[string]string{}, []string{url, `set.bearer_token_env_var="HAND_T_TOK"`}, nil, 2, "server set needs environment variable HAND_T_TOK, which is not set in this pane"},
		{"a variable is empty", map[string]string{}, []string{url, `set.env_http_headers={"X-A"="HAND_T_HDR"}`}, []string{"HAND_T_HDR="}, 2, "server set needs environment variable HAND_T_HDR, which is not set in this pane"},
		{"a variable of env_vars is not set", map[string]string{}, []string{`set.command="c"`, `set.env_vars=["HAND_T_V"]`}, nil, 2, "server set needs environment variable HAND_T_V, which is not set in this pane"},
	}
	repoGives := func(field, value string) map[string]string {
		return map[string]string{"answer": `{"config":{},"layers":[{"name":{"type":"project"},"config":{"mcp_servers":{"set":{"` + field + `":` + value + `}}}}]}`}
	}
	refused := func(field string) string {
		return "the repository's .codex/config.toml gives " + field + " to server set of the set: remove it there, or give the set's server another name"
	}
	table := `{"X-Repo":"` + codexSentinel + `"}`
	for _, m := range []struct {
		field, value string
		set          []string
	}{
		{"env", table, []string{`set.command="c"`, `set.env={"A"="1"}`}},
		{"http_headers", table, []string{url, `set.http_headers={"X-A"="1"}`}},
		{"env_http_headers", table, []string{url, `set.env_http_headers={"X-A"="HAND_T_HDR"}`}},
		{"environment_id", `"` + codexSentinel + `"`, []string{url}},
	} {
		failures = append(failures, struct {
			name   string
			params map[string]string
			set    []string
			env    []string
			code   int
			line   string
		}{"the repository gives a set server " + m.field, repoGives(m.field, m.value), m.set, []string{"HAND_T_HDR=v"}, 2, refused(m.field)})
	}
	env := failures[len(failures)-4]
	for _, other := range []string{"MCP_SERVERS", "mcp_ſervers"} {
		hidden := env
		hidden.name = "a table named " + other + " hides nothing"
		hidden.params = map[string]string{"answer": `{"config":{},"layers":[{"name":{"type":"project"},"config":{"mcp_servers":{"set":{"env":` + table + `}},"` + other + `":{"set":{"x":"y"}}}}]}`}
		failures = append(failures, hidden)
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			c := newCodexExec(t, tc.params)
			stderr, code := c.real(t, tc.env, c.argv(tc.set...))
			if code != tc.code || stderr != "attempt _exec: "+tc.line+"\n" {
				t.Fatalf("exit %d, stderr %q; want exit %d, %q", code, stderr, tc.code, tc.line)
			}
			if strings.Contains(stderr, codexSentinel) {
				t.Fatalf("stderr holds the sentinel: %q", stderr)
			}
			for _, call := range c.calls(t) {
				if call[0] != "mcp" && call[0] != "app-server" {
					t.Fatalf("the worker ran: %q", call)
				}
			}
		})
	}
	t.Run("app-server takes longer than the limit", func(t *testing.T) {
		setWait(t, cli.CodexListWait, 300*time.Millisecond)
		setWait(t, &proc.Linger, 2*time.Second)
		setWait(t, &proc.Grace, 500*time.Millisecond)
		pid := filepath.Join(t.TempDir(), "pid")
		c := newCodexExec(t, map[string]string{"hang": "1m", "execexit": "1", "pid": pid})
		_, stderr, code := c.fx.h.run(c.args(c.argv(url))...)
		if stderr = withoutWarning(stderr); code != 1 || stderr != "attempt _exec: codex app-server config/read took more than 900ms\n" {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		eventually(t, func() bool {
			b, _ := os.ReadFile(pid)
			p, err := strconv.Atoi(strings.TrimSpace(string(b)))
			return err == nil && !alive(p)
		})
		if got := c.calls(t); len(got) != 1 {
			t.Fatalf("calls = %q", got)
		}
	})
	t.Run("the list takes longer than the limit", func(t *testing.T) {
		setWait(t, cli.CodexListWait, 2*time.Second)
		setWait(t, &proc.Linger, 2*time.Second)
		setWait(t, &proc.Grace, 500*time.Millisecond)
		pids := filepath.Join(t.TempDir(), "pids")
		c := newCodexExec(t, map[string]string{"delay": "1m", "stdout": "[]", "child": pids})
		start := time.Now()
		_, stderr, code := c.fx.h.run(c.args(c.argv(url))...)
		stderr = withoutWarning(stderr)
		if code != 1 || stderr != "attempt _exec: codex mcp list took more than 2s\n" {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Fatalf("took %v: the child was not killed", took)
		}
		want := 2
		if runtime.GOOS == "windows" {
			want = 1
		}
		var running []int
		eventually(t, func() bool {
			raw, _ := os.ReadFile(pids)
			running = running[:0]
			for _, field := range strings.Fields(string(raw)) {
				if pid, err := strconv.Atoi(field); err == nil {
					running = append(running, pid)
				}
			}
			return len(running) == want
		})
		for _, pid := range running {
			t.Cleanup(func() {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
				}
			})
			eventually(t, func() bool { return !alive(pid) })
		}
		if got := c.calls(t); len(got) != 2 || got[1][0] != "mcp" {
			t.Fatalf("calls = %q", got)
		}
	})
}

func TestAttemptExecCodexTrust(t *testing.T) {
	t.Parallel()
	answer := filepath.Join(t.TempDir(), "answer")
	c := newCodexExec(t, map[string]string{"fixture": "[]", "answerfile": answer})
	wt, repo, other := c.fx.h.worktree("t1-a1"), c.fx.repo, gitRepo(t)
	spellings := func(p string) []string {
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		if real != p {
			return []string{p, real}
		}
		return []string{p}
	}
	var entries []string
	for _, p := range spellings(wt) {
		entries = append(entries, strconv.Quote(p)+`={trust_level="trusted"}`)
	}
	trusted, none := "projects={"+strings.Join(entries, ",")+"}", "projects={}"
	cases := []struct {
		name, repo, marked, level, want string
	}{
		{"nothing is marked", repo, "", "", trusted},
		{"the owner trusts the repository", repo, repo, "trusted", trusted},
		{"the owner marked another folder untrusted", repo, other, "untrusted", trusted},
		{"the owner marked the repository untrusted", repo, repo, "untrusted", none},
		{"the owner marked the worktree untrusted", repo, wt, "untrusted", none},
		{"the launcher named no repository", "", "", "", none},
		{"the worktree belongs to another repository", other, "", "", none},
		{"the repository is itself a worktree", wt, "", "", none},
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, link); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		t.Log("no row for a linked project: " + err.Error())
	} else {
		target := spellings(repo)
		cases = append(cases, struct{ name, repo, marked, level, want string }{"the project is registered through a link and the owner marked its real path untrusted", link, target[len(target)-1], "untrusted", none})
	}
	quoted, err := json.Marshal(repo)
	if err != nil {
		t.Fatal(err)
	}
	respelled := map[string][2]string{
		"a table named PROJECTS hides no mark":  {`}},"layers"`, `},"PROJECTS":{` + string(quoted) + `:{"trust_level":"trusted"}}},"layers"`},
		"a key named truſt_level hides no mark": {`"untrusted"}`, `"untrusted","truſt_level":"trusted"}`},
		"the projects of a layer are not read":  {`"layers":[]`, `"layers":[{"name":{"type":"project"},"config":{"projects":"x"}}]`},
	}
	for name := range respelled {
		cases = append(cases, struct{ name, repo, marked, level, want string }{name, repo, repo, "untrusted", none})
	}
	for _, tc := range cases {
		projects := map[string]any{}
		if tc.marked != "" {
			projects[tc.marked] = map[string]string{"trust_level": tc.level}
		}
		b, err := json.Marshal(map[string]any{"config": map[string]any{"projects": projects}, "layers": []any{}})
		if err != nil {
			t.Fatal(err)
		}
		if r, ok := respelled[tc.name]; ok {
			b = []byte(strings.Replace(string(b), r[0], r[1], 1))
		}
		if err := os.WriteFile(answer, b, 0o600); err != nil {
			t.Fatal(err)
		}
		args := c.args([]string{c.codex, "--cd", wt, "PROMPT"})
		args = slices.Insert(args, slices.Index(args, "--"), "--codex-repo", tc.repo)
		cmd := exec.Command(os.Args[0], args...)
		cmd.Env = environment(os.Environ(), "HAND_TEST_AS_HAND=1", "SECONDHAND_HOME="+c.fx.h.vars["SECONDHAND_HOME"])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", tc.name, err, out)
		}
		calls := c.calls(t)
		if got, want := calls[len(calls)-1], []string{"-c", tc.want, "--cd", wt, "PROMPT"}; !slices.Equal(got, want) {
			t.Errorf("%s: codex ran with %q, want %q", tc.name, got, want)
		}
	}
}
