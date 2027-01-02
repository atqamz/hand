//go:build unix

package flock

import (
	"errors"
	"os"
	"syscall"
)

func Release(f *os.File) error {
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return f.Close()
}

func Lock(f *os.File, wait bool) (bool, error) {
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	err := syscall.Flock(int(f.Fd()), how)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}

func Share(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_SH) }

func openLock(path string) (*os.File, error) { return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) }

func named(f *os.File, stat func(string) (os.FileInfo, error)) (bool, error) {
	open, err := f.Stat()
	if err != nil {
		return false, err
	}
	now, err := stat(f.Name())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(open, now), nil
}

func discard(f *os.File) {
	_ = os.Remove(f.Name())
	_ = Release(f)
}
