package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/state"
)

type writeRig struct{ home, root, claude, codex string }

func (r writeRig) getenv(name string) string {
	return map[string]string{"HOME": r.home, "SECONDHAND_HOME": r.root, "CLAUDE_CONFIG_DIR": r.claude, "CODEX_HOME": r.codex}[name]
}

func (r writeRig) file() string { return filepath.Join(r.root, AccountsFile) }

func (r writeRig) text(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(r.file())
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func keepAccount(Account) error { return nil }

func TestAChangeOfTheAccountsKeepsTheRestOfTheFile(t *testing.T) {
	t.Parallel()
	quote := func(path string) string {
		b, _ := json.Marshal(path)
		return string(b)
	}
	stop := errors.New("a worker uses it")
	add := func(harness, name string) func(writeRig) error {
		return func(r writeRig) error { _, err := AddAccount(r.getenv, harness, name); return err }
	}
	remove := func(harness, name string, before func(Account) error) func(writeRig) error {
		return func(r writeRig) error { return RemoveAccount(r.getenv, harness, name, before, keepAccount) }
	}
	hold := func(harness, name string) func(writeRig) error {
		return func(r writeRig) error { _, _, err := HoldSignIn(r.getenv, harness, name); return err }
	}
	const listed = `{"note":{"z":1,"a":[2.50]},"claude":{"work":"ROOT/w","side":"ROOT/s"}}`
	const omp = `"omp":{"work":{"folder":"ROOT/o","seen":[1.50,null]},"default":true}`
	const later = `{` + omp + `,"claude":{"work":"ROOT/w"},"opencode":["b",{"z":1,"a":2}],"omp":7}`
	for _, c := range []struct {
		name, before string
		change       func(writeRig) error
		want         string
		fails        error
		says         string
	}{
		{"add without a file", "", add("codex", "work"), `{"codex":{"work":"ROOT/accounts/codex-work"}}`, nil, ""},
		{"add beside what Hand does not know", listed, add("claude", "new"), `{"note":{"z":1,"a":[2.50]},"claude":{"work":"ROOT/w","side":"ROOT/s","new":"ROOT/accounts/claude-new"}}`, nil, ""},
		{"add after a byte order mark", "\ufeff" + `{"claude":{}}`, add("claude", "new"), `{"claude":{"new":"ROOT/accounts/claude-new"}}`, nil, ""},
		{"remove", listed, remove("claude", "work", keepAccount), `{"note":{"z":1,"a":[2.50]},"claude":{"side":"ROOT/s"}}`, nil, ""},
		{"add to a later Hand's file", later, add("claude", "new"), `{` + omp + `,"claude":{"work":"ROOT/w","new":"ROOT/accounts/claude-new"},"opencode":["b",{"z":1,"a":2}],"omp":7}`, nil, ""},
		{"remove from a later Hand's file", later, remove("claude", "work", keepAccount), `{` + omp + `,"claude":{},"opencode":["b",{"z":1,"a":2}],"omp":7}`, nil, ""},
		{"remove a later Hand's account", later, remove("omp", "work", keepAccount), "", state.ErrNotFound, "does not know omp accounts"},
		{"sign in to a later Hand's account", later, hold("omp", "work"), "", state.ErrNotFound, "does not know omp accounts"},
		{"add beside a key that is no name", `{"Claude":{}}`, add("claude", "new"), "", state.ErrInvalid, "not claude or codex"},
		{"remove a used one", listed, remove("claude", "work", func(Account) error { return stop }), "", stop, "a worker uses it"},
		{"remove an unlisted one", listed, remove("codex", "work", keepAccount), "", state.ErrNotFound, `no codex account "work"`},
		{"add a listed name", listed, add("claude", "work"), "", state.ErrConflict, "listed already"},
		{"add a listed folder", `{"claude":{"other":"ROOT/accounts/claude-new"}}`, add("claude", "new"), "", state.ErrConflict, "folder of claude (other)"},
		{"add over a file", listed, add("claude", "file"), "", state.ErrConflict, "not a folder"},
		{"add to a cut file", `{"claude":{"work":`, add("claude", "new"), "", state.ErrInvalid, "not JSON"},
		{"remove from a cut file", `{"claude":{"work":`, remove("claude", "work", keepAccount), "", state.ErrInvalid, "not JSON"},
		{"add beside a bad folder", `{"claude":{"work":"~/w"}}`, add("claude", "new"), "", state.ErrInvalid, "absolute path"},
		{"add beside a name listed twice", `{"claude":{"work":"ROOT/w","work":"ROOT/s"}}`, add("claude", "new"), "", state.ErrInvalid, "listed twice"},
		{"a parent folder", listed, add("claude", "../../etc"), "", state.ErrInvalid, "cannot name"},
		{"a folder below", listed, add("claude", "a/b"), "", state.ErrInvalid, "cannot name"},
		{"a backslash", listed, add("claude", `a\b`), "", state.ErrInvalid, "cannot name"},
		{"dots", listed, add("claude", ".."), "", state.ErrInvalid, "cannot name"},
		{"no name", listed, add("claude", ""), "", state.ErrInvalid, "cannot name"},
		{"the default login", listed, add("claude", "default"), "", state.ErrInvalid, "cannot name"},
		{"another harness", listed, add("gemini", "work"), "", state.ErrInvalid, "not claude or codex"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := writeRig{home: t.TempDir(), root: t.TempDir()}
			fill := func(s string) string {
				inner := func(s string) string { return strings.Trim(quote(s), `"`) }
				return strings.NewReplacer("ROOT", inner(r.root), "/", inner(string(filepath.Separator))).Replace(s)
			}
			if err := os.Mkdir(filepath.Join(r.root, "accounts"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(r.root, "accounts", "claude-file"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			before := fill(c.before)
			if before != "" {
				if err := os.WriteFile(r.file(), []byte(before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := c.change(r)
			got := r.text(t)
			if c.fails != nil {
				if !errors.Is(err, c.fails) || !strings.Contains(err.Error(), c.says) || got != before {
					t.Fatalf("err %v, file %s", err, got)
				}
				return
			}
			var flat bytes.Buffer
			if err != nil || json.Compact(&flat, []byte(got)) != nil || flat.String() != fill(c.want) {
				t.Fatalf("err %v, file %s, want %s", err, got, fill(c.want))
			}
			if _, err := LoadAccounts(r.getenv); err != nil {
				t.Fatal(err)
			}
			left, _ := filepath.Glob(r.file() + "*")
			if len(left) != 2 {
				t.Fatalf("files = %q, want the file and its lock", left)
			}
		})
	}
}

func TestAChoiceAndASignInGoOnWhereNoLockCanBeMade(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("this user can write everywhere")
	}
	for name, mode := range map[string]os.FileMode{"none": 0, "one to read": 0o400, "one of somebody else": 0o001} {
		store := t.TempDir()
		r := writeRig{home: t.TempDir(), root: t.TempDir()}
		if err := os.WriteFile(filepath.Join(store, AccountsFile), []byte(`{"claude":{"work":"/made/up"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(store, AccountsFile), r.file()); err != nil {
			t.Fatal(err)
		}
		lock := filepath.Join(store, AccountsFile+".lock")
		for _, file := range []string{lock, filepath.Join(store, AccountsFile+".claude-work.lock")} {
			if mode == 0 {
				continue
			}
			if err := os.WriteFile(file, nil, mode); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(store, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(store, 0o700) })
		release, err := HoldAccounts(r.getenv)
		if refused := mode == 0o001; refused != errors.Is(err, fs.ErrPermission) || !refused && err != nil {
			t.Errorf("a choice, lock file %s: %v", name, err)
		}
		if err == nil {
			if held, err := flock.Held(lock); held != (mode == 0o400) || err != nil {
				t.Errorf("a choice, lock file %s: held %t, %v", name, held, err)
			}
			release()
		}
		a, release, err := HoldSignIn(r.getenv, "claude", "work")
		if err != nil {
			t.Fatalf("a sign-in, lock file %s: %v", name, err)
		}
		for _, want := range []bool{mode == 0o400, false} {
			if held, err := SignInHeld(r.getenv, a); held != want || errors.Is(err, fs.ErrPermission) != (mode == 0o001) {
				t.Errorf("a sign-in, lock file %s: held %t, want %t, %v", name, held, want, err)
			}
			release()
		}
		begun := false
		begin := func(Account) error { begun = true; return nil }
		if err := RemoveAccount(r.getenv, "claude", "work", begin, keepAccount); !errors.Is(err, fs.ErrPermission) || begun {
			t.Errorf("a removal without its lock: %v, begun %t", err, begun)
		}
	}
}

func TestAnAddedAccountGetsAPrivateFolderOfHand(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	own := filepath.Join(home, ".secondhand")
	for name, c := range map[string]struct {
		r    writeRig
		root string
	}{
		"Hand's own folder":   {writeRig{home: home}, own},
		"a folder of its own": {writeRig{home: home, root: filepath.Join(home, "a b")}, filepath.Join(home, "a b")},
	} {
		shared, earlier, here := filepath.Join(c.root, "accounts"), filepath.Join(home, ".claude-work"), filepath.Join(c.root, "accounts", "claude-here")
		for _, folder := range []string{earlier, here} {
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(folder, "login"), []byte("made up"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, account := range []string{"work", "here"} {
			a, err := AddAccount(c.r.getenv, "claude", account)
			if want := filepath.Join(shared, "claude-"+account); err != nil || !SameFolder(a.Folder, want) {
				t.Fatalf("%s: %+v, %v, want the folder %s", name, a, err, want)
			}
		}
		for folder, want := range map[string]int{filepath.Join(shared, "claude-work"): 0, here: 1, earlier: 1} {
			if files, err := os.ReadDir(folder); err != nil || len(files) != want {
				t.Errorf("%s: %s holds %v, %v, want %d", name, folder, files, err, want)
			}
		}
		if runtime.GOOS == "windows" {
			continue
		}
		for folder, want := range map[string]os.FileMode{shared: 0o700, filepath.Join(shared, "claude-work"): 0o700, here: 0o755, earlier: 0o755} {
			if info, err := os.Stat(folder); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: %s is %v, %v, want %v", name, folder, info.Mode(), err, want)
			}
		}
	}
}

func TestAnAddedAccountIsNotTheDefaultLogin(t *testing.T) {
	t.Parallel()
	r := writeRig{home: t.TempDir(), root: t.TempDir()}
	if err := os.Mkdir(filepath.Join(r.home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(r.root, "accounts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(r.home, ".claude"), filepath.Join(r.root, "accounts", "claude-work")); err != nil {
		t.Skip(err)
	}
	if _, err := AddAccount(r.getenv, "claude", "work"); !errors.Is(err, state.ErrConflict) || r.text(t) != "" {
		t.Fatalf("err %v, file %q", err, r.text(t))
	}
}

func TestAnAddedAccountIsNotTheChosenDefaultLogin(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	r := writeRig{home: t.TempDir(), root: root, claude: filepath.Join(root, "accounts", "claude-work")}
	if _, err := AddAccount(r.getenv, "claude", "work"); !errors.Is(err, state.ErrConflict) || r.text(t) != "" {
		t.Fatalf("the folder of CLAUDE_CONFIG_DIR: err %v, file %q", err, r.text(t))
	}
	if _, err := AddAccount(r.getenv, "claude", "side"); err != nil {
		t.Fatal(err)
	}
}

func TestTheChosenDefaultLoginIsNotRemoved(t *testing.T) {
	t.Parallel()
	folder, link := t.TempDir(), filepath.Join(t.TempDir(), "link")
	named := []string{folder, folder + string(filepath.Separator)}
	if os.Symlink(folder, link) == nil {
		named = append(named, link)
	}
	for _, harness := range []string{"claude", "codex"} {
		file, err := json.Marshal(map[string]map[string]string{harness: {"work": folder, "side": t.TempDir()}})
		if err != nil {
			t.Fatal(err)
		}
		for _, login := range named {
			for variable, r := range map[string]writeRig{
				"CLAUDE_CONFIG_DIR": {home: t.TempDir(), root: t.TempDir(), claude: login},
				"CODEX_HOME":        {home: t.TempDir(), root: t.TempDir(), codex: login},
			} {
				if err := os.WriteFile(r.file(), file, 0o600); err != nil {
					t.Fatal(err)
				}
				getenv, _ := DefaultEnv(r.getenv, func() []string { return nil })
				err := RemoveAccount(getenv, harness, "work", keepAccount, func(Account) error {
					t.Error("the removal went on")
					return nil
				})
				if !errors.Is(err, state.ErrConflict) || !strings.Contains(err.Error(), variable+" names the folder of "+state.AccountLabel(harness, "work")) || r.text(t) != string(file) {
					t.Errorf("%s=%s: err %v, file %s", variable, login, err, r.text(t))
				}
				if err := RemoveAccount(getenv, harness, "side", keepAccount, keepAccount); err != nil {
					t.Errorf("another account: %v", err)
				}
			}
		}
	}
}

func TestARemovalThatEndsInAFaultPutsTheAccountBack(t *testing.T) {
	t.Parallel()
	const file = `{ "note":1, "claude":{"work":"ROOT/w"} }`
	stop := errors.New("a worker uses it")
	for _, edited := range []string{"", `{"claude":{"hand":"ROOT/h"}}`} {
		r := writeRig{home: t.TempDir(), root: t.TempDir()}
		root, _ := json.Marshal(r.root + string(filepath.Separator))
		fill := func(s string) string { return strings.ReplaceAll(s, "ROOT/", string(root[1:len(root)-1])) }
		if err := os.WriteFile(r.file(), []byte(fill(file)), 0o600); err != nil {
			t.Fatal(err)
		}
		err := RemoveAccount(r.getenv, "claude", "work", keepAccount, func(a Account) error {
			if listed, _ := LoadAccounts(r.getenv); len(listed) != 0 || a.Name != "work" {
				t.Errorf("%v is listed while %v goes", listed, a)
			}
			if edited != "" {
				if err := os.WriteFile(r.file(), []byte(fill(edited)), 0o600); err != nil {
					t.Error(err)
				}
			}
			return stop
		})
		want := fill(file)
		if edited != "" {
			want = fill(edited)
		}
		lost := "claude (work) could not be put back into accounts.json and is no longer listed, so write it into the file again with its folder " + filepath.Join(r.root, "w")
		if !errors.Is(err, stop) || strings.Contains(err.Error(), lost) != (edited != "") || r.text(t) != want {
			t.Fatalf("edited %q: err %v, file %s, want %s", edited, err, r.text(t), want)
		}
	}
}

func TestTwoWritersOfTheAccountsLoseNothing(t *testing.T) {
	t.Parallel()
	r := writeRig{home: t.TempDir(), root: t.TempDir()}
	roots := []writeRig{r, r}
	if err := os.WriteFile(r.file(), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if linked := (writeRig{home: r.home, root: t.TempDir()}); os.Symlink(r.file(), linked.file()) == nil {
		roots[1] = linked
	}
	const writers = 16
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			if _, err := AddAccount(roots[i%2].getenv, "claude", fmt.Sprintf("n%d", i)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if listed, err := LoadAccounts(r.getenv); err != nil || len(listed) != writers {
		t.Fatalf("%d of %d accounts are listed, %v", len(listed), writers, err)
	}
}

func TestAChangeOfTheAccountsFollowsALinkedFile(t *testing.T) {
	t.Parallel()
	r := writeRig{home: t.TempDir(), root: t.TempDir()}
	kept := filepath.Join(t.TempDir(), "kept.json")
	if err := os.WriteFile(kept, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(kept, r.file()); err != nil {
		t.Skip(err)
	}
	if _, err := AddAccount(r.getenv, "claude", "work"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(r.file())
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v %v", info, err)
	}
	if b, _ := os.ReadFile(kept); !strings.Contains(string(b), "work") {
		t.Fatalf("the linked file = %s", b)
	}
	if err := os.Remove(kept); err != nil {
		t.Fatal(err)
	}
	if _, err := AddAccount(r.getenv, "claude", "side"); !errors.Is(err, state.ErrConflict) {
		t.Fatalf("a link that leads nowhere: %v", err)
	}
	if info, err := os.Lstat(r.file()); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link that leads nowhere was replaced: %v %v", info, err)
	}
}
