package testtmp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func Run(m *testing.M) int {
	cleanup, err := leaveFleet()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer cleanup()
	return m.Run()
}

func leaveFleet() (cleanup func(), err error) {
	_ = os.Unsetenv("HAND_HOME")
	inside := false
	for _, dir := range []string{os.TempDir(), os.Getenv("GOTMPDIR")} {
		if dir == "" {
			continue
		}
		in, err := inFleet(dir)
		if err != nil {
			return nil, err
		}
		inside = inside || in
	}
	if !inside {
		return func() {}, nil
	}
	roots := []string{"/var/tmp"}
	if c, err := os.UserCacheDir(); err == nil {
		roots = append(roots, c)
	}
	for _, root := range roots {
		if in, err := inFleet(root); err != nil || in {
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

func inFleet(dir string) (bool, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return false, err
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for {
		info, err := os.Stat(filepath.Join(dir, "hand.db"))
		switch {
		case err == nil && info.Mode().IsRegular():
			return true, nil
		case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return false, err
		}
		if filepath.Dir(dir) == dir {
			return false, nil
		}
		dir = filepath.Dir(dir)
	}
}
