package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMkdirBelowNeverCreatesItsBase(t *testing.T) {
	t.Parallel()
	base := filepath.Join(t.TempDir(), "base")
	for _, dir := range []string{base, filepath.Join(base, "a", "b"), filepath.Dir(base)} {
		if err := MkdirBelow(base, dir, 0o700); err == nil {
			t.Errorf("MkdirBelow(%s) succeeded without a base", dir)
		}
	}
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatalf("the base exists: %v", err)
	}
	if err := os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := MkdirBelow(base, filepath.Join(base, "a", "b"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if fi, err := os.Stat(filepath.Join(base, "a", "b")); err != nil || !fi.IsDir() {
		t.Fatalf("no folder below the base: %v", err)
	}
}
