package flock

import (
	"errors"
	"os"
	"runtime"
	"syscall"
)

func Held(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if runtime.GOOS != "windows" && (errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS)) {
		f, err = os.Open(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer Release(f)
	ok, err := Lock(f, false)
	return !ok && err == nil, err
}
