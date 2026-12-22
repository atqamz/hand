//go:build !windows

package cli_test

import (
	"strings"
	"syscall"
	"testing"
)

func TestStartNoteIsNotReadFromANamedPipe(t *testing.T) {
	t.Parallel()
	fx, path := startWithoutRoot(t, false)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if out := fx.h.ok("attempt", "stop", "a1"); !strings.Contains(out, "root process already gone") || strings.Contains(out, "start step") {
		t.Fatalf("stop = %q", out)
	}
}
