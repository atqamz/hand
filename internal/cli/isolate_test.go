package cli_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/atqamz/hand/internal/cli"
)

func leaveFleetTemp() (cleanup func(), err error) {
	_ = os.Unsetenv("HAND_HOME")
	inside := false
	for _, dir := range []string{os.TempDir(), os.Getenv("GOTMPDIR")} {
		if dir == "" {
			continue
		}
		fleet, err := cli.FindHome(dir)
		if err != nil {
			return nil, err
		}
		inside = inside || fleet != ""
	}
	if !inside {
		return func() {}, nil
	}
	roots := []string{"/var/tmp"}
	if c, err := os.UserCacheDir(); err == nil {
		roots = append(roots, c)
	}
	for _, root := range roots {
		if fleet, err := cli.FindHome(root); err != nil || fleet != "" {
			continue
		}
		dir, err := os.MkdirTemp(root, "hand-test-")
		if err != nil {
			continue
		}
		for _, k := range []string{"TMPDIR", "TMP", "TEMP", "GOTMPDIR"} {
			_ = os.Setenv(k, dir)
		}
		return func() { _ = os.RemoveAll(dir) }, nil
	}
	return nil, fmt.Errorf("a temp dir is inside a fleet home and no folder outside one is available; set TMPDIR and GOTMPDIR to a folder outside every fleet")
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
		if err != nil {
			return err
		}
		if d.IsDir() && path == filepath.Join(home, "scratch") {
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
	for _, c := range []struct {
		name           string
		linked, goOnly bool
	}{{"direct", false, false}, {"symlink", true, false}, {"GOTMPDIR only", false, true}} {
		linked := c.linked
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			h.ok("init")
			if err := os.WriteFile(filepath.Join(h.home, "hand.version"), []byte(`{"version":"0.0.1","commit":"sentinel","schema":1}`), 0o600); err != nil {
				t.Fatal(err)
			}
			tmp := filepath.Join(h.home, "scratch", "t0-a0")
			if err := os.MkdirAll(tmp, 0o755); err != nil {
				t.Fatal(err)
			}
			if linked {
				link := filepath.Join(t.TempDir(), "tmp")
				if err := os.Symlink(tmp, link); err != nil {
					t.Skip(err)
				}
				tmp = link
			}
			before := fleetFiles(t, h.home)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(exe, "-test.run=^TestLuvusShowOutsideAFleet$")
			outside := tmp
			if c.goOnly {
				outside = t.TempDir()
			}
			cmd.Env = environment(os.Environ(), "GOTMPDIR="+tmp, "TMPDIR="+outside, "TMP="+outside, "TEMP="+outside, "HAND_HOME="+h.home)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("child: %v\n%s", err, out)
			}
			after := fleetFiles(t, h.home)
			for path, b := range before {
				if a, ok := after[path]; !ok {
					t.Errorf("%s removed", path)
				} else if !bytes.Equal(b, a) {
					t.Errorf("%s changed", path)
				}
			}
			for path := range after {
				if _, ok := before[path]; !ok {
					t.Errorf("%s appeared", path)
				}
			}
		})
	}
}
