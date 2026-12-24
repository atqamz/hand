//go:build unix

package proc

import "syscall"

const softStop = true

func running(pid int) bool { return syscall.Kill(pid, 0) == nil }
