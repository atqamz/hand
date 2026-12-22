//go:build unix

package flock

import (
	"path/filepath"
	"syscall"
	"testing"
)

func TestReleaseUnlocksWhileACopyOfTheDescriptorIsOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	first, second := open(t, path), open(t, path)
	if ok, err := Lock(first, false); !ok || err != nil {
		t.Fatalf("first lock = %v, %v", ok, err)
	}
	child, err := syscall.Dup(int(first.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(child)
	_ = Release(first)
	if ok, err := Lock(second, false); !ok || err != nil {
		t.Fatalf("lock after release = %v, %v; want true, nil", ok, err)
	}
}
