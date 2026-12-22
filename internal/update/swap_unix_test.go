//go:build unix

package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAProgramIsWrittenWithNoProcessStarting(t *testing.T) {
	program := bytes.Repeat([]byte("x"), 2<<20)
	var archive bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&archive, gzip.NoCompression)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "hand", Mode: 0o755, Size: int64(len(program))})
	_, _ = tw.Write(program)
	_ = tw.Close()
	_ = gz.Close()
	for _, c := range []struct {
		name  string
		feed  []byte
		write func(src, dir string) error
	}{
		{"unpacked from a release", archive.Bytes(), func(src, dir string) error { return extract(src, "hand", filepath.Join(dir, "hand")) }},
		{"staged over the target", program, func(src, dir string) error { _, err := stage(src, filepath.Join(dir, "hand")); return err }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "source")
			if err := syscall.Mkfifo(src, 0o600); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- c.write(src, dir) }()
			w, err := os.OpenFile(src, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(c.feed[:len(c.feed)/2]); err != nil {
				t.Fatal(err)
			}
			open := syscall.ForkLock.TryLock()
			if open {
				syscall.ForkLock.Unlock()
			}
			_, werr := w.Write(c.feed[len(c.feed)/2:])
			_ = w.Close()
			if err := <-done; err != nil || werr != nil {
				t.Fatal(err, werr)
			}
			if open {
				t.Fatal("a process can start while the program is open for writing, and running the program then fails with text file busy")
			}
		})
	}
}
