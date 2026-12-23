//go:build unix

package proc

import (
	"os"
	"os/exec"
	"syscall"
)

type tree struct{ pid int }

func apart(cmd *exec.Cmd) { Detach(cmd) }

func startTree(cmd *exec.Cmd) (tree, error) {
	NewGroup(cmd)
	if err := cmd.Start(); err != nil {
		return tree{}, err
	}
	return tree{cmd.Process.Pid}, nil
}

func (t tree) ask() { _ = syscall.Kill(-t.pid, syscall.SIGTERM) }

func (t tree) left() bool { return syscall.Kill(-t.pid, 0) == nil }

func (t tree) kill() { _ = syscall.Kill(-t.pid, syscall.SIGKILL) }

func SoftStop(p *os.Process) error { return p.Signal(syscall.SIGTERM) }
