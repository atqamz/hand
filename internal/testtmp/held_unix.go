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

func inUse(string) bool { return false }
