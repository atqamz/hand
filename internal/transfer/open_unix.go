//go:build unix

package transfer

import "syscall"

const openFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
