//go:build !windows

package fakeuhp

import (
	"os"
	"path/filepath"
	"testing"
)

var listen = listenUnix

func ShortSocket(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "uhp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s")
}
