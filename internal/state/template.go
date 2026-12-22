package state

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fsx"
)

var useTemplate = testing.Testing()

var templateImage = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "hand-template-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "hand.db")
	s, err := openDatabase(path, time.Now)
	if err != nil {
		return nil, err
	}
	if err := s.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

func copyTemplate(path string) {
	for _, p := range []string{path, path + "-wal", path + "-journal"} {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			return
		}
	}
	image, err := templateImage()
	if err != nil {
		return
	}
	tmp := path + ".template"
	if err := os.WriteFile(tmp, image, 0o644); err == nil {
		err = fsx.Rename(tmp, path)
		if err == nil {
			return
		}
	}
	_ = os.Remove(tmp)
}
