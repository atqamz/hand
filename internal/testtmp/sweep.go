package testtmp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/atqamz/hand/internal/flock"
)

const (
	prefix = "hand-test-"
	mark   = "run.lock"
)

func claim(root string) (dir string, done func(), err error) {
	dir, err = os.MkdirTemp(root, prefix)
	if err != nil {
		return "", nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, mark), os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil {
		if _, err = flock.Lock(f, true); err == nil {
			err = keepInChildren(f)
		}
		if err == nil {
			_, err = f.WriteString("held\n")
		}
		if err != nil {
			_ = f.Close()
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	return dir, func() {
		_ = f.Close()
		remove(dir)
	}, nil
}

func sweep(root string) {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		if dir := filepath.Join(root, e.Name()); mine(dir) && ended(dir) && !inUse(dir) {
			remove(dir)
		}
	}
}

func ended(dir string) bool {
	f, err := os.OpenFile(filepath.Join(dir, mark), os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if ok, err := flock.Lock(f, false); !ok || err != nil {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Size() > 0
}

func remove(dir string) {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, _ error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	entries, err := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != mark {
			err = errors.Join(err, os.RemoveAll(filepath.Join(dir, e.Name())))
		}
	}
	if err == nil {
		_ = os.RemoveAll(dir)
	}
}
