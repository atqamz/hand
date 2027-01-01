package flock

import (
	"os"
	"path/filepath"
)

func Hold(path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := Lock(lock, true); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return func() { _ = Release(lock) }, nil
}
