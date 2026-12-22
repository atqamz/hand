//go:build unix

package luvus_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/atqamz/hand/internal/luvus"
)

func TestKeepMakesTheCopyReadOnly(t *testing.T) {
	pin, err := luvus.Keep(context.Background(), t.TempDir(), fakeLuvus(t, "0.14.3", ""), nil, pinnedAt)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(pin.Path); err != nil || fi.Mode().Perm() != 0o555 {
		t.Fatalf("copy mode = %v, %v", fi.Mode(), err)
	}
}

func TestKeepWritesItsCopyWithNoProcessStarting(t *testing.T) {
	program := bytes.Repeat([]byte("x"), 2<<20)
	src := filepath.Join(t.TempDir(), "luvus")
	if err := syscall.Mkfifo(src, 0o600); err != nil {
		t.Fatal(err)
	}
	store, done := t.TempDir(), make(chan error, 1)
	go func() {
		_, _, err := luvus.CopyHashed(store, src, "")
		done <- err
	}()
	w, err := os.OpenFile(src, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(program[:len(program)/2]); err != nil {
		t.Fatal(err)
	}
	open := syscall.ForkLock.TryLock()
	if open {
		syscall.ForkLock.Unlock()
	}
	_, werr := w.Write(program[len(program)/2:])
	_ = w.Close()
	if err := <-done; err != nil || werr != nil {
		t.Fatal(err, werr)
	}
	if open {
		t.Fatal("a process can start while the copy is open for writing, and running the copy then fails with text file busy")
	}
}
