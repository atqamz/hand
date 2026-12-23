package cli

import (
	"bytes"
	"io"
	"os"
	"os/signal"

	"golang.org/x/sys/windows"
)

func readHidden(f *os.File, prompt io.Writer, text string, limit int) ([]byte, error) {
	h := windows.Handle(f.Fd())
	var old uint32
	if err := windows.GetConsoleMode(h, &old); err != nil {
		return nil, err
	}
	restore := func() {
		_ = windows.FlushConsoleInputBuffer(h)
		_ = windows.SetConsoleMode(h, old)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	done := make(chan struct{})
	defer func() {
		signal.Stop(sig)
		close(done)
	}()
	go func() {
		select {
		case <-sig:
			restore()
			os.Exit(130)
		case <-done:
		}
	}()
	if err := windows.SetConsoleMode(h, old&^windows.ENABLE_ECHO_INPUT|windows.ENABLE_LINE_INPUT|windows.ENABLE_PROCESSED_INPUT); err != nil {
		return nil, err
	}
	defer restore()
	if _, err := io.WriteString(prompt, text); err != nil {
		return nil, err
	}
	defer func() { _, _ = io.WriteString(prompt, "\r\n") }()
	var value []byte
	buf := make([]byte, 4096)
	for len(value) <= limit {
		n, err := f.Read(buf)
		if err != nil {
			return nil, errSecretAborted
		}
		if i := bytes.IndexByte(buf[:n], '\n'); i >= 0 {
			if i < n-1 {
				return nil, errMoreLines
			}
			return bytes.TrimSuffix(append(value, buf[:i]...), []byte("\r")), nil
		}
		value = append(value, buf[:n]...)
	}
	return value, nil
}
