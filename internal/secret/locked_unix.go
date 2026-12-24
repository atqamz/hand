//go:build !windows

package secret

import (
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func runnable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && unix.Access(path, unix.X_OK) == nil
}

func locked(real string) bool {
	uid := os.Getuid()
	for path := real; ; path = filepath.Dir(path) {
		info, err := os.Stat(path)
		if err != nil {
			return false
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(owner.Uid) == uid || unix.Access(path, unix.W_OK) == nil {
			return false
		}
		if path == filepath.Dir(path) {
			return true
		}
	}
}
