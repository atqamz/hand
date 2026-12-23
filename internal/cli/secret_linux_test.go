package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

type firstWrite struct {
	once sync.Once
	done chan struct{}
}

func (w *firstWrite) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.done) })
	return len(p), nil
}

func openPty(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo terminal: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	conn, err := master.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	var ioctlErr error
	if err := conn.Control(func(fd uintptr) {
		if ioctlErr = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); ioctlErr == nil {
			n, ioctlErr = unix.IoctlGetInt(int(fd), unix.TIOCGPTN)
		}
	}); err != nil || ioctlErr != nil {
		t.Skipf("no pseudo terminal: %v %v", err, ioctlErr)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo terminal: %v", err)
	}
	t.Cleanup(func() { _ = slave.Close() })
	return master, slave
}

func TestSecretValueIsTypedWithoutAnEcho(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		typed, want string
		err         error
		rejected    bool
	}{
		"enter":            {typed: "made-up value\r", want: "made-up value"},
		"backspace":        {typed: "made-upX\x7f é\x7f\r", want: "made-up "},
		"erase the line":   {typed: "junk\x15made-up\n", want: "made-up"},
		"end of input":     {typed: "made-up\x04", want: "made-up"},
		"ctrl-c":           {typed: "made-up\x03", err: errSecretAborted},
		"two lines pasted": {typed: "made-up\nsecond-line\n", err: errMoreLines},
		"an arrow key":     {typed: "made-up\x1b[D\r", rejected: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			master, slave := openPty(t)
			conn, err := slave.SyscallConn()
			if err != nil {
				t.Fatal(err)
			}
			mode := func() (got unix.Termios) {
				_ = conn.Control(func(fd uintptr) {
					if t, err := unix.IoctlGetTermios(int(fd), getAttr); err == nil {
						got = *t
					}
				})
				return got
			}
			before := mode()
			prompt := &firstWrite{done: make(chan struct{})}
			var value []byte
			result := make(chan error, 1)
			go func() {
				var err error
				value, err = readHidden(slave, prompt, "Value: ", 1024)
				result <- err
			}()
			select {
			case <-prompt.done:
			case err := <-result:
				t.Fatalf("no prompt: %v", err)
			}
			if _, err := master.WriteString(c.typed); err != nil {
				t.Fatal(err)
			}
			err = <-result
			switch {
			case c.rejected:
				if err == nil {
					t.Fatal("a control key was taken as text")
				}
			case !errors.Is(err, c.err) || string(value) != c.want:
				t.Fatalf("read %d bytes, %v", len(value), err)
			}
			if mode() != before {
				t.Fatal("the terminal keeps the hidden mode")
			}
			if _, err := slave.WriteString("end-of-screen"); err != nil {
				t.Fatal(err)
			}
			var screen []byte
			buf := make([]byte, 256)
			for !bytes.Contains(screen, []byte("end-of-screen")) {
				n, err := master.Read(buf)
				if err != nil {
					t.Fatal(err)
				}
				screen = append(screen, buf[:n]...)
			}
			if bytes.Contains(screen, []byte("made")) {
				t.Fatal("the typed value was echoed")
			}
		})
	}
}
