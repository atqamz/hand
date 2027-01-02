//go:build unix

package flock

import (
	"os"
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

func TestRemoveLeavesALockInAReadOnlyFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes from a read-only folder")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "x.lock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	Remove(path)
	if ok, err := Lock(open(t, path), false); !ok || err != nil {
		t.Fatalf("the lock after a refused removal = %v, %v", ok, err)
	}
}
