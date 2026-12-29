//go:build windows

package fakeuhp

import (
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const pipePrefix = `\\.\pipe\`

var pipes atomic.Int64

func ShortSocket(testing.TB) string {
	return fmt.Sprintf(`%shand-uhp-%d-%d-%d`, pipePrefix, os.Getpid(), time.Now().UnixNano(), pipes.Add(1))
}

func listen(socket string) (func() (conn, error), func(), error) {
	if !strings.HasPrefix(socket, pipePrefix) {
		return listenUnix(socket)
	}
	path, err := windows.UTF16PtrFromString(socket)
	if err != nil {
		return nil, nil, err
	}
	instance := func() (windows.Handle, error) {
		return windows.CreateNamedPipe(path, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED, windows.PIPE_TYPE_BYTE|windows.PIPE_WAIT, windows.PIPE_UNLIMITED_INSTANCES, 1<<16, 1<<16, 0, nil)
	}
	next, err := instance()
	if err != nil {
		return nil, nil, err
	}
	stopped, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(next)
		return nil, nil, err
	}
	done := make(chan struct{})
	accept := func() (_ conn, failed error) {
		defer func() {
			if failed != nil {
				close(done)
			}
		}()
		connected, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			_ = windows.CloseHandle(next)
			return nil, err
		}
		defer windows.CloseHandle(connected)
		h, ov := next, windows.Overlapped{HEvent: connected}
		var pin runtime.Pinner
		pin.Pin(&ov)
		defer pin.Unpin()
		err = windows.ConnectNamedPipe(h, &ov)
		if errors.Is(err, windows.ERROR_IO_PENDING) {
			var first uint32
			first, err = windows.WaitForMultipleObjects([]windows.Handle{stopped, connected}, false, windows.INFINITE)
			var n uint32
			if err != nil || first == windows.WAIT_OBJECT_0 {
				_ = windows.CancelIoEx(h, &ov)
				_ = windows.GetOverlappedResult(h, &ov, &n, true)
				_ = windows.CloseHandle(h)
				return nil, net.ErrClosed
			}
			err = windows.GetOverlappedResult(h, &ov, &n, true)
		}
		if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) && !errors.Is(err, windows.ERROR_NO_DATA) {
			_ = windows.CloseHandle(h)
			return nil, err
		}
		if next, err = instance(); err != nil {
			_ = windows.CloseHandle(h)
			return nil, err
		}
		return os.NewFile(uintptr(h), socket), nil
	}
	return accept, func() {
		_ = windows.SetEvent(stopped)
		<-done
		_ = windows.CloseHandle(stopped)
	}, nil
}
