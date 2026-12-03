//go:build !linux

package proc

import "os/exec"

func DieWithParent(*exec.Cmd) {}
