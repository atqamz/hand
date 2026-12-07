package cli_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func insideFleet(dir string) bool {
	for dir, _ = filepath.Abs(dir); ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(filepath.Join(dir, "hand.db")); err == nil && info.Mode().IsRegular() {
			return true
		}
		if filepath.Dir(dir) == dir {
			return false
		}
	}
}

func leaveFleetTemp() (cleanup func(), err error) {
	_ = os.Unsetenv("HAND_HOME")
	if !insideFleet(os.TempDir()) {
		return func() {}, nil
	}
	roots := []string{"/var/tmp"}
	if c, err := os.UserCacheDir(); err == nil {
		roots = append(roots, c)
	}
	for _, root := range roots {
		if insideFleet(root) {
			continue
		}
		dir, err := os.MkdirTemp(root, "hand-test-")
		if err != nil {
			continue
		}
		for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
			_ = os.Setenv(k, dir)
		}
		return func() { _ = os.RemoveAll(dir) }, nil
	}
	return nil, fmt.Errorf("the temp dir %s is inside a fleet home and no folder outside one is available; set TMPDIR to a folder outside every fleet", os.TempDir())
}

func runIsolated(m *testing.M) int {
	cleanup, err := leaveFleetTemp()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer cleanup()
	return m.Run()
}

func fleetFiles(t *testing.T, home string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() && path == filepath.Join(home, "scratch") {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			b, err := os.ReadFile(path)
			files[path] = b
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestATempDirInsideAFleetHomeNeverTouchesIt(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	if err := os.WriteFile(filepath.Join(h.home, "hand.version"), []byte(`{"version":"0.0.1","commit":"sentinel","schema":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(h.home, "scratch", "t0-a0")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	before := fleetFiles(t, h.home)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestLuvusShowOutsideAFleet$")
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp, "HAND_HOME="+h.home)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("child: %v\n%s", err, out)
	}
	after := fleetFiles(t, h.home)
	for path, b := range before {
		if !bytes.Equal(b, after[path]) {
			t.Errorf("%s changed", path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("%s appeared", path)
		}
	}
}
