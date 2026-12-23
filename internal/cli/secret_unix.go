//go:build unix

package cli

import (
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

func readHidden(f *os.File, prompt io.Writer, text string, limit int) ([]byte, error) {
	fd := int(f.Fd())
	old, err := unix.IoctlGetTermios(fd, getAttr)
	if err != nil {
		return nil, err
	}
	set := func(req uint, t *unix.Termios) error { return unix.IoctlSetTermios(fd, req, t) }
	quiet := *old
	quiet.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG
	quiet.Cc[unix.VMIN], quiet.Cc[unix.VTIME] = 1, 0
	restore := func() {
		_ = set(setAttrFlush, old)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	done := make(chan struct{})
	defer func() {
		signal.Stop(sig)
		close(done)
	}()
	go func() {
		select {
		case s := <-sig:
			restore()
			signal.Stop(sig)
			_ = syscall.Kill(os.Getpid(), s.(syscall.Signal))
		case <-done:
		}
	}()
	if err := set(setAttr, &quiet); err != nil {
		return nil, err
	}
	defer restore()
	if _, err := io.WriteString(prompt, text); err != nil {
		return nil, err
	}
	defer func() { _, _ = io.WriteString(prompt, "\n") }()
	var value []byte
	buf := make([]byte, 4096)
	for {
		n, err := f.Read(buf)
		if err != nil {
			return nil, err
		}
		for i, b := range buf[:n] {
			switch b {
			case '\n', '\r':
				more := n - i - 1
				quiet.Cc[unix.VMIN], quiet.Cc[unix.VTIME] = 0, 1
				if more == 0 && set(setAttr, &quiet) == nil {
					more, _ = f.Read(buf)
				}
				if more > 0 {
					return nil, errMoreLines
				}
				return value, nil
			case 3, 28:
				return nil, errSecretAborted
			case 4:
				if len(value) == 0 {
					return nil, errSecretAborted
				}
				return value, nil
			case 8, 127:
				_, size := utf8.DecodeLastRune(value)
				value = value[:len(value)-size]
			case 21:
				value = value[:0]
			default:
				if b < 32 && b != '\t' {
					return nil, errors.New("the value has a key that is not text, such as an arrow key; nothing was stored")
				}
				value = append(value, b)
			}
		}
		if len(value) > limit {
			return value, nil
		}
	}
}
