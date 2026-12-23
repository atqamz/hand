package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

func fakeNpmMain(args []string) int {
	p := fakebin.Params()
	fakebin.Append(p["count"], "x")
	if p["pid"] != "" {
		fakebin.Append(p["pid"], strconv.Itoa(os.Getpid()))
	}
	if d, err := time.ParseDuration(p["sleep"]); err == nil {
		time.Sleep(d)
	}
	if p["fail"] != "" || strings.Join(args, " ") != "prefix -g" {
		return 1
	}
	fmt.Println(p["prefix"])
	return 0
}

func exeFile(t *testing.T, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

type places struct {
	path, prefix, data, local, home string
	env                             map[string]string
}

func newPlaces(t *testing.T) *places {
	root := t.TempDir()
	p := &places{path: filepath.Join(root, "path"), prefix: filepath.Join(root, "npm"), data: filepath.Join(root, "data"), local: filepath.Join(root, "local"), home: filepath.Join(root, "home")}
	p.env = map[string]string{"NPM_CONFIG_PREFIX": p.prefix, "XDG_DATA_HOME": p.data, "LOCALAPPDATA": p.local, "HOME": p.home, "USERPROFILE": p.home}
	for _, d := range []string{p.path, p.home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func (p *places) npm() string {
	if runtime.GOOS == "windows" {
		return p.prefix
	}
	return filepath.Join(p.prefix, "bin")
}

func (p *places) gh() string { return filepath.Join(p.data, "gh", "copilot") }

func (p *places) mise() string { return filepath.Join(p.data, "mise", "shims") }

func (p *places) find(name string) (string, error) {
	return Find(name, Env{Path: p.path, Getenv: func(k string) string { return p.env[k] }})
}

func TestFindLooksInPathThenNpmThenGh(t *testing.T) {
	p := newPlaces(t)
	if _, err := p.find("copilot"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "copilot not found on PATH") {
		t.Fatalf("nothing installed: err = %v", err)
	}
	gh := exeFile(t, p.gh(), "copilot")
	npm := exeFile(t, p.npm(), "copilot")
	onPath := exeFile(t, p.path, "copilot")
	for _, tc := range []struct{ name, want string }{{"PATH, npm and gh", onPath}, {"npm and gh", npm}, {"gh only", gh}} {
		got, err := p.find("copilot")
		if err != nil || got != tc.want {
			t.Fatalf("%s: found %s, %v; want %s", tc.name, got, err, tc.want)
		}
		if err := os.Remove(tc.want); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.find("copilot"); err == nil {
		t.Fatal("found copilot after every copy was removed")
	}
}

func TestFindFallsBackForCopilotOnly(t *testing.T) {
	p := newPlaces(t)
	exeFile(t, p.gh(), "claude")
	exeFile(t, p.npm(), "claude")
	if got, err := p.find("claude"); err == nil {
		t.Fatalf("claude found as %s outside PATH", got)
	}
}

func TestFindLooksInMiseShims(t *testing.T) {
	p := newPlaces(t)
	if _, err := p.find("omp"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "omp not found on PATH") {
		t.Fatalf("nothing installed: err = %v", err)
	}
	for _, name := range []string{"omp", "claude"} {
		want := exeFile(t, p.mise(), name)
		if got, err := p.find(name); err != nil || got != want {
			t.Fatalf("%s: found %s, %v; want %s", name, got, err, want)
		}
	}
	onPath := exeFile(t, p.path, "omp")
	if got, err := p.find("omp"); err != nil || got != onPath {
		t.Fatalf("PATH: found %s, %v; want %s", got, err, onPath)
	}
}

func TestFindPrefersMiseShimsToNpmAndGhForCopilot(t *testing.T) {
	p := newPlaces(t)
	want := exeFile(t, p.mise(), "copilot")
	exeFile(t, p.npm(), "copilot")
	exeFile(t, p.gh(), "copilot")
	if got, err := p.find("copilot"); err != nil || got != want {
		t.Fatalf("found %s, %v; want %s", got, err, want)
	}
}

func TestFindAcceptsASymlinkShim(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink shims are a unix shape")
	}
	p := newPlaces(t)
	target := exeFile(t, filepath.Join(t.TempDir(), "bin"), "mise")
	want := filepath.Join(p.mise(), "omp")
	if err := os.MkdirAll(p.mise(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, want); err != nil {
		t.Fatal(err)
	}
	if got, err := p.find("omp"); err != nil || got != want {
		t.Fatalf("found %s, %v; want %s", got, err, want)
	}
}

func TestFindPrefersMiseDataDirThenXdgThenHome(t *testing.T) {
	p := newPlaces(t)
	p.env["MISE_DATA_DIR"] = filepath.Join(t.TempDir(), "mise")
	mise := exeFile(t, filepath.Join(p.env["MISE_DATA_DIR"], "shims"), "omp")
	xdg := exeFile(t, p.mise(), "omp")
	fallback, fallbackName := filepath.Join(p.home, ".local", "share", "mise", "shims"), "home"
	if runtime.GOOS == "windows" {
		fallback, fallbackName = filepath.Join(p.local, "mise", "shims"), "local app data"
	}
	home := exeFile(t, fallback, "omp")
	for _, tc := range []struct {
		name  string
		unset string
		want  string
	}{
		{"MISE_DATA_DIR", "", mise},
		{"XDG_DATA_HOME", "MISE_DATA_DIR", xdg},
		{fallbackName, "XDG_DATA_HOME", home},
	} {
		if tc.unset != "" {
			delete(p.env, tc.unset)
		}
		if got, err := p.find("omp"); err != nil || got != tc.want {
			t.Fatalf("%s: found %s, %v; want %s", tc.name, got, err, tc.want)
		}
		if err := os.Remove(tc.want); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFindWithoutHomeOrMiseDataDirReportsNotOnPath(t *testing.T) {
	p := newPlaces(t)
	for _, k := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "XDG_DATA_HOME", "MISE_DATA_DIR"} {
		delete(p.env, k)
	}
	env := Env{Path: p.path, Getenv: func(k string) string { return p.env[k] }}
	if dirs := fallbackDirs("omp", env); len(dirs) != 0 {
		t.Fatalf("fallback dirs without a home = %q, want none", dirs)
	}
	if _, err := Find("omp", env); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "omp not found on PATH") {
		t.Fatalf("err = %v", err)
	}
}

func TestFindIgnoresADirectoryNamedLikeTheBinary(t *testing.T) {
	p := newPlaces(t)
	name := "copilot"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.MkdirAll(filepath.Join(p.gh(), name), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := p.find("copilot"); err == nil {
		t.Fatalf("found a directory as %s", got)
	}
}

func TestFindReadsTheGhFolderFromHomeWhenXdgIsUnset(t *testing.T) {
	p := newPlaces(t)
	delete(p.env, "XDG_DATA_HOME")
	want := exeFile(t, filepath.Join(p.home, ".local", "share", "gh", "copilot"), "copilot")
	if got, err := p.find("copilot"); err != nil || got != want {
		t.Fatalf("found %s, %v; want %s", got, err, want)
	}
}

func TestFindHonoursBothSpellingsOfTheNpmPrefix(t *testing.T) {
	p := newPlaces(t)
	delete(p.env, "NPM_CONFIG_PREFIX")
	p.env["npm_config_prefix"] = p.prefix
	want := exeFile(t, p.npm(), "copilot")
	if got, err := p.find("copilot"); err != nil || got != want {
		t.Fatalf("found %s, %v; want %s", got, err, want)
	}
}

func TestMiseShimsDirFollowsMiseDataFolderRules(t *testing.T) {
	miseData := filepath.Join(t.TempDir(), "mise-data")
	for _, tc := range []struct {
		name string
		goos string
		env  map[string]string
		want string
	}{
		{"mise data dir", "linux", map[string]string{"MISE_DATA_DIR": miseData, "XDG_DATA_HOME": "/x", "HOME": "/h"}, filepath.Join(miseData, "shims")},
		{"relative mise data dir falls through", "linux", map[string]string{"MISE_DATA_DIR": "m", "XDG_DATA_HOME": "/x"}, "/x/mise/shims"},
		{"linux xdg", "linux", map[string]string{"XDG_DATA_HOME": "/x", "HOME": "/h"}, "/x/mise/shims"},
		{"linux home", "linux", map[string]string{"HOME": "/h"}, "/h/.local/share/mise/shims"},
		{"macos home", "darwin", map[string]string{"HOME": "/Users/u"}, "/Users/u/.local/share/mise/shims"},
		{"windows local app data", "windows", map[string]string{"LOCALAPPDATA": `C:\L`}, filepath.Join(`C:\L`, "mise", "shims")},
		{"windows xdg", "windows", map[string]string{"XDG_DATA_HOME": `C:\X`, "LOCALAPPDATA": `C:\L`}, filepath.Join(`C:\X`, "mise", "shims")},
		{"windows relative mise data dir falls through", "windows", map[string]string{"MISE_DATA_DIR": "m", "LOCALAPPDATA": `C:\L`}, filepath.Join(`C:\L`, "mise", "shims")},
		{"windows ignores user profile", "windows", map[string]string{"USERPROFILE": `C:\U`}, ""},
		{"no home", "linux", map[string]string{}, ""},
	} {
		if got := miseShimsDir(func(k string) string { return tc.env[k] }, tc.goos); got != filepath.FromSlash(tc.want) {
			t.Errorf("%s: dir = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestGhCopilotDirFollowsGhsDataFolderRules(t *testing.T) {
	for _, tc := range []struct {
		name string
		goos string
		env  map[string]string
		want string
	}{
		{"linux home", "linux", map[string]string{"HOME": "/h"}, "/h/.local/share/gh/copilot"},
		{"linux xdg", "linux", map[string]string{"HOME": "/h", "XDG_DATA_HOME": "/x"}, "/x/gh/copilot"},
		{"macos ignores Library", "darwin", map[string]string{"HOME": "/Users/u"}, "/Users/u/.local/share/gh/copilot"},
		{"macos xdg", "darwin", map[string]string{"HOME": "/Users/u", "XDG_DATA_HOME": "/x"}, "/x/gh/copilot"},
		{"windows local app data", "windows", map[string]string{"LocalAppData": `C:\L`, "USERPROFILE": `C:\U`}, filepath.Join(`C:\L`, "GitHub CLI", "copilot")},
		{"windows xdg first", "windows", map[string]string{"LocalAppData": `C:\L`, "XDG_DATA_HOME": `C:\X`}, filepath.Join(`C:\X`, "gh", "copilot")},
		{"windows profile", "windows", map[string]string{"USERPROFILE": `C:\U`}, filepath.Join(`C:\U`, ".local", "share", "gh", "copilot")},
		{"linux ignores LocalAppData", "linux", map[string]string{"HOME": "/h", "LocalAppData": "/l"}, "/h/.local/share/gh/copilot"},
		{"no home", "linux", map[string]string{}, ""},
	} {
		if got := ghCopilotDir(func(k string) string { return tc.env[k] }, tc.goos); got != filepath.FromSlash(tc.want) {
			t.Errorf("%s: dir = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestGhFolderHoldsCopilotExeOnWindows(t *testing.T) {
	dir := t.TempDir()
	want := filepath.Join(dir, "copilot.exe")
	if err := os.WriteFile(want, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := lookPathExt("copilot", dir, ".COM;.EXE;.BAT;.CMD"); err != nil || got != want {
		t.Fatalf("lookPathExt = %s, %v", got, err)
	}
}

func TestNpmBinDirIsThePrefixOnWindowsAndItsBinElsewhere(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct{ goos, prefix, want string }{
		{"linux", root, filepath.Join(root, "bin")},
		{"darwin", root, filepath.Join(root, "bin")},
		{"windows", root, root},
		{"linux", "relative", ""},
		{"linux", "", ""},
	} {
		if got := npmBinDir(tc.prefix, tc.goos); got != tc.want {
			t.Errorf("%s %q: dir = %q, want %q", tc.goos, tc.prefix, got, tc.want)
		}
	}
}

type npmLab struct {
	*places
	count string
}

func newNpmLab(t *testing.T, params map[string]string) *npmLab {
	p := newPlaces(t)
	delete(p.env, "NPM_CONFIG_PREFIX")
	l := &npmLab{p, filepath.Join(t.TempDir(), "count")}
	fakebin.Install(t, p.path, "npm", "npm", mergeParams(params, map[string]string{"prefix": p.prefix, "count": l.count}))
	return l
}

func (l *npmLab) spawns() int {
	b, _ := os.ReadFile(l.count)
	return strings.Count(string(b), "\n")
}

func TestFindAsksNpmForItsGlobalPrefixOnceBetweenCalls(t *testing.T) {
	l := newNpmLab(t, nil)
	want := exeFile(t, l.npm(), "copilot")
	for i := range 3 {
		if got, err := l.find("copilot"); err != nil || got != want {
			t.Fatalf("call %d: found %s, %v; want %s", i, got, err, want)
		}
	}
	if n := l.spawns(); n != 1 {
		t.Fatalf("npm ran %d times, want 1", n)
	}
}

func TestFindDoesNotSpawnNpmWhenPathHasCopilot(t *testing.T) {
	l := newNpmLab(t, nil)
	want := exeFile(t, l.path, "copilot")
	if got, err := l.find("copilot"); err != nil || got != want || l.spawns() != 0 {
		t.Fatalf("found %s, %v after %d spawns; want %s and none", got, err, l.spawns(), want)
	}
}

func TestFindDoesNotSpawnNpmWhenThePrefixIsSet(t *testing.T) {
	l := newNpmLab(t, nil)
	l.env["NPM_CONFIG_PREFIX"] = l.prefix
	want := exeFile(t, l.npm(), "copilot")
	if got, err := l.find("copilot"); err != nil || got != want || l.spawns() != 0 {
		t.Fatalf("found %s, %v after %d spawns; want %s and none", got, err, l.spawns(), want)
	}
}

func TestFindSkipsNpmThatFailsOrHangs(t *testing.T) {
	old := npmTimeout
	npmTimeout = 200 * time.Millisecond
	t.Cleanup(func() { npmTimeout = old })
	shortKeeper(t)
	pid := filepath.Join(t.TempDir(), "pid")
	for name, params := range map[string]map[string]string{"failing": {"fail": "1"}, "slow": {"sleep": "1m", "pid": pid}} {
		l := newNpmLab(t, params)
		exeFile(t, l.npm(), "copilot")
		want := exeFile(t, l.gh(), "copilot")
		start := time.Now()
		got, err := l.find("copilot")
		if err != nil || got != want {
			t.Fatalf("%s npm: found %s, %v; want the gh copy %s", name, got, err, want)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("%s npm: took %v", name, d)
		}
		_, err = l.find("copilot")
		for end := time.Now().Add(30 * time.Second); l.spawns() == 0 && time.Now().Before(end); {
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil || l.spawns() != 1 {
			t.Fatalf("%s npm: second find err = %v after %d spawns, want the answer cached", name, err, l.spawns())
		}
	}
	awaitEnd(t, pid)
}
