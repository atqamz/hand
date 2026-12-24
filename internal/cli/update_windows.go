package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync"

	"golang.org/x/sys/windows"

	"github.com/atqamz/hand/internal/state"
)

func stopEventName(pid int) (*uint16, error) {
	return windows.UTF16PtrFromString(`Local\hand-stop-` + strconv.Itoa(pid))
}

func untilStopAsked(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, end := context.WithCancel(parent)
	name, err := stopEventName(os.Getpid())
	if err != nil {
		return ctx, end
	}
	asked, _ := windows.CreateEvent(nil, 1, 0, name)
	if asked == 0 {
		return ctx, end
	}
	over, _ := windows.CreateEvent(nil, 1, 0, nil)
	if over == 0 {
		_ = windows.CloseHandle(asked)
		return ctx, end
	}
	waited := make(chan struct{})
	go func() {
		defer close(waited)
		if n, err := windows.WaitForMultipleObjects([]windows.Handle{asked, over}, false, windows.INFINITE); err == nil && n == windows.WAIT_OBJECT_0 {
			end()
		}
	}()
	return ctx, sync.OnceFunc(func() {
		_ = windows.SetEvent(over)
		<-waited
		_ = windows.CloseHandle(asked)
		_ = windows.CloseHandle(over)
		end()
	})
}

func askStop(pid int) bool {
	name, err := stopEventName(pid)
	if err != nil {
		return false
	}
	asked, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(asked)
	return windows.SetEvent(asked) == nil
}

func stopOne(pid int, marker string) error {
	if !rootAlive(pid, marker) {
		return nil
	}
	if askStop(pid) && waitGone(pid, marker, updateGrace) {
		return nil
	}
	terminate(uint32(pid), marker)
	if waitGone(pid, marker, killGrace) {
		return nil
	}
	return fmt.Errorf("%w: process %d is still alive after TerminateProcess", state.ErrConflict, pid)
}
