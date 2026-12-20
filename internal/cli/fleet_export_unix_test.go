//go:build !windows

package cli_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestFleetExportWithFilesSkipsSymlinksAndFifos(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	home := h.home
	h.ok("init", "--name", "special")
	writeImportFile(t, home, "memory/plain.md", "plain\n")
	writeImportFile(t, home, "reports/t1/result.md", "result\n")
	for _, rel := range []string{"memory/token-link", "reports/token-link"} {
		if err := os.Symlink("../board.token", filepath.Join(home, filepath.FromSlash(rel))); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"memory/pipe", "reports/pipe"} {
		if err := syscall.Mkfifo(filepath.Join(home, filepath.FromSlash(rel)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "special")
	if _, stderr, code := h.run("fleet", "export", "--with-files", "--out", out); code != 0 {
		t.Fatalf("export: exit %d: %s", code, stderr)
	}
	m := readExportManifest(t, out)
	want := []string{"memory/operator.md", "memory/plain.md", "reports/t1/result.md"}
	if len(m.Files) != len(want) {
		t.Fatalf("files = %+v, want %v", m.Files, want)
	}
	for i, f := range m.Files {
		if f.Path != want[i] || !f.Copied {
			t.Fatalf("file[%d] = %+v, want %s copied", i, f, want[i])
		}
	}
	for _, rel := range []string{"memory/token-link", "reports/token-link", "memory/pipe", "reports/pipe"} {
		if _, err := os.Lstat(filepath.Join(out, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Fatalf("special file %s appears in the export: %v", rel, err)
		}
	}
}

func TestFleetExportCleansUpAPartialWrite(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can read a mode 000 file")
	}
	h := newHarness(t)
	home := h.home
	h.ok("init", "--name", "partial")
	writeImportFile(t, home, "memory/a.txt", "readable\n")
	writeImportFile(t, home, "memory/z.txt", "unreadable\n")
	if err := os.Chmod(filepath.Join(home, "memory", "z.txt"), 0o000); err != nil {
		t.Fatal(err)
	}

	newOut := filepath.Join(t.TempDir(), "partial-new")
	if _, _, code := h.run("fleet", "export", "--with-files", "--out", newOut); code == 0 {
		t.Fatal("export succeeded despite an unreadable plain file")
	}
	if _, err := os.Lstat(newOut); !os.IsNotExist(err) {
		t.Fatalf("partial export left %s behind: %v", newOut, err)
	}

	empty := t.TempDir()
	if err := os.Chmod(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, code := h.run("fleet", "export", "--with-files", "--out", empty); code == 0 {
		t.Fatal("export succeeded despite an unreadable plain file")
	}
	entries, err := os.ReadDir(empty)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("partial export left %d entries in existing directory", len(entries))
	}
	fi, err := os.Stat(empty)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o755 {
		t.Fatalf("existing directory mode = %o after failed export, want 755", fi.Mode().Perm())
	}
}
