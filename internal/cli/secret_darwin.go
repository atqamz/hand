package cli

import "golang.org/x/sys/unix"

const (
	getAttr      = unix.TIOCGETA
	setAttr      = unix.TIOCSETA
	setAttrFlush = unix.TIOCSETAF
)
