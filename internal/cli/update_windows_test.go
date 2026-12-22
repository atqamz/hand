package cli

import (
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/luvus"
)

func TestAStopReturnsWithOnlyTheProcessesItLeavesStillAlive(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		stop      func(int, string) error
		childLeft bool
	}{
		"stopOne leaves the child": {stopOne, true},
		"stopRoot takes the child": {stopRoot, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command("cmd", "/c", "ping -n 60 127.0.0.1 >nul")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			pid := cmd.Process.Pid
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			var kid member
			deadline := time.Now().Add(10 * time.Second)
			for kid.pid == 0 && time.Now().Before(deadline) {
				if root, ok := (winProcesses{}).pin(uint32(pid)); ok {
					tree, _ := growTree(winProcesses{}, []member{root})
					if len(tree) > 1 {
						kid = tree[1]
					}
					for _, m := range tree {
						m.release()
					}
				}
				time.Sleep(50 * time.Millisecond)
			}
			if kid.pid == 0 {
				t.Fatal("no child process started")
			}
			t.Cleanup(func() { terminate(kid.pid, kid.marker) })
			marker, err := luvus.ProcStartMarker(pid)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.stop(pid, marker); err != nil {
				t.Fatal(err)
			}
			if rootAlive(pid, marker) {
				t.Fatalf("process %d survived", pid)
			}
			if left := rootAlive(int(kid.pid), kid.marker); left != c.childLeft {
				t.Fatalf("child %s alive = %v, want %v", strconv.Itoa(int(kid.pid)), left, c.childLeft)
			}
		})
	}
}

func TestTerminateSkipsAProcessWithAnotherStartMarker(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("cmd", "/c", "ping -n 60 127.0.0.1 >nul")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	marker, err := luvus.ProcStartMarker(pid)
	if err != nil {
		t.Fatal(err)
	}
	terminate(uint32(pid), "windows:1")
	if !rootAlive(pid, marker) {
		t.Fatal("terminate killed a process whose start marker did not match")
	}
	terminate(uint32(pid), marker)
	if !waitGone(pid, marker, 5*time.Second) {
		t.Fatalf("process %d survived terminate with its own marker", pid)
	}
}
