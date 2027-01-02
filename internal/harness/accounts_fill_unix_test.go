//go:build linux || darwin

package harness

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWriteNewRemovesAFileThatItCannotWrite(t *testing.T) {
	t.Parallel()
	path := os.Getenv("HAND_TEST_WRITE_NEW")
	if path == "" {
		child := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		child.Env = append(os.Environ(), "HAND_TEST_WRITE_NEW="+filepath.Join(t.TempDir(), "CLAUDE.md"))
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	limit.Cur = 0
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	err := writeNew(path, "a line")
	if _, left := os.Lstat(path); !errors.Is(err, syscall.EFBIG) || !errors.Is(left, fs.ErrNotExist) {
		t.Fatalf("write = %v, the file = %v", err, left)
	}
}
