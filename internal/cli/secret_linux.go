package cli

import "golang.org/x/sys/unix"

const (
	getAttr      = unix.TCGETS
	setAttr      = unix.TCSETS
	setAttrFlush = unix.TCSETSF
)
