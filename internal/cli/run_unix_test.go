//go:build unix

package cli_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestRunForwardsCtrlCAndReturnsChildCode(t *testing.T) {
	root := t.TempDir()
	fleet := runFleetHome(t, `{}`)
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	countPath := filepath.Join(dir, "count")
	errPath := filepath.Join(dir, "err")
	self := runSelfExe(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "--home", fleet, "run", "--slot", "heavy", "--", self, "__run_helper__", "signal", ready, countPath)
	cmd.Env = handRunEnv(root)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	f, err := os.Create(errPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = f
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	t.Cleanup(func() {
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	})
	eventuallyWithin(t, 10*time.Second, func() bool { _, err := os.Stat(ready); return err == nil })
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 42 {
		t.Fatalf("wait = %v; want exit 42; count=%q stderr=%q", err, readTrimmed(countPath), readTrimmed(errPath))
	}
	if got := readTrimmed(countPath); got != "1" {
		t.Fatalf("child received SIGINT %s times, want 1", got)
	}
}
