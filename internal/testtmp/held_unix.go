//go:build unix

package testtmp

import (
	"os"
	"syscall"
)

func keepInChildren(f *os.File) error {
	_, err := syscall.Dup(int(f.Fd()))
	return err
}

func mine(dir string) bool {
	info, err := os.Lstat(dir)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

func inUse(string) bool { return false }
