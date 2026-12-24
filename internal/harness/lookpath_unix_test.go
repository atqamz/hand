//go:build unix

package harness

import (
	"errors"
	"github.com/atqamz/hand/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLookPathWantsAnAbsoluteExecutable(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LookPath("codex", "relative:"+dir); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("non-executable err = %v", err)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := LookPath("codex", "relative:"+dir); err != nil || got != bin {
		t.Fatalf("lookpath = %s, %v", got, err)
	}
	if got, err := LookPath(bin, ""); err != nil || got != bin {
		t.Fatalf("lookpath of a full path = %s, %v", got, err)
	}
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "codex"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{plain, sub, filepath.Join(dir, "absent"), "sub/codex", "./codex"} {
		if got, err := LookPath(name, dir); got != "" || !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), name+" is not an executable file at an absolute path") {
			t.Errorf("%s = %q, %v; want a refusal", name, got, err)
		}
	}
}

func TestFindIgnoresANonExecutableGhCopy(t *testing.T) {
	p := newPlaces(t)
	bin := exeFile(t, p.gh(), "copilot")
	if err := os.Chmod(bin, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := p.find("copilot"); err == nil {
		t.Fatalf("found a non-executable file as %s", got)
	}
}
