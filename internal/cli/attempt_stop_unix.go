//go:build unix

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"time"

	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

func stopRoot(pid int, marker string) error {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if !rootAlive(pid, marker) {
			return nil
		}
		if err := syscall.Kill(-pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		grace := stopGrace
		if sig == syscall.SIGKILL {
			grace = killGrace
		}
		if waitGone(pid, marker, grace) {
			return nil
		}
	}
	return fmt.Errorf("%w: root process %d is still alive after SIGKILL", state.ErrConflict, pid)
}

func stopGroup(pid int, marker string) error {
	if err := stopRoot(pid, marker); err != nil {
		return err
	}
	if _, err := luvus.ProcStartMarker(pid); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	for deadline := time.Now().Add(killGrace); syscall.Kill(-pid, 0) == nil && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}
