package flock

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

func TestTakeHoldsAloneWhileTheFileIsRemoved(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "x.lock")
	var holders, doubled atomic.Int32
	var takers, removers sync.WaitGroup
	done := make(chan struct{})
	for range 4 {
		removers.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
					Remove(path)
					runtime.Gosched()
				}
			}
		})
	}
	for i := range 16 {
		takers.Go(func() {
			for range 1000 {
				f, ok, err := Take(path, i%2 == 0)
				if err != nil {
					t.Error(err)
					return
				}
				if !ok {
					continue
				}
				if holders.Add(1) != 1 {
					doubled.Add(1)
				}
				runtime.Gosched()
				holders.Add(-1)
				_ = Release(f)
				Remove(path)
			}
		})
	}
	takers.Wait()
	close(done)
	removers.Wait()
	if n := doubled.Load(); n != 0 {
		t.Fatalf("two takers held the lock %d times", n)
	}
	Remove(path)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the lock file stayed: %v", err)
	}
}

func TestRemoveLeavesWhatItMayNot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	held, ok, err := Take(at("held"), false)
	if !ok || err != nil {
		t.Fatalf("take = %v, %v", ok, err)
	}
	defer Release(held)
	if err := os.Mkdir(at("folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at("target"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	kept := []string{"held", "folder", "target"}
	if err := os.Symlink(at("target"), at("link")); err == nil {
		kept = append(kept, "link")
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	for _, name := range kept {
		if name != "target" {
			Remove(at(name))
		}
		if _, err := os.Lstat(at(name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	Remove(at("absent"))
	if _, err := os.Lstat(at("absent")); !os.IsNotExist(err) {
		t.Errorf("Remove made the file it should remove: %v", err)
	}
}
