package proc

import (
	"os"
	"os/exec"

	"golang.org/x/sys/windows"
)

type tree struct {
	job  windows.Handle
	root *os.Process
}

func apart(cmd *exec.Cmd) {
	NewGroup(cmd)
	NoWindow(cmd)
}

func startTree(cmd *exec.Cmd) (tree, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err == nil {
		err = windows.AssignProcessToJobObject(job, windows.CurrentProcess())
	}
	if err != nil {
		job = 0
	}
	if err := cmd.Start(); err != nil {
		return tree{}, err
	}
	return tree{job, cmd.Process}, nil
}

func (t tree) ask() {}

func (t tree) left() bool { return false }

func (t tree) kill() {
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, keptStopped)
	}
	_ = t.root.Kill()
}

func SoftStop(*os.Process) error { return nil }
