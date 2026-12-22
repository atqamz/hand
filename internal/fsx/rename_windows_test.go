package fsx

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRenameWaitsForAHandleToClose(t *testing.T) {
	for _, open := range []string{"source", "target"} {
		t.Run(open, func(t *testing.T) {
			dir := t.TempDir()
			paths := map[string]string{"source": filepath.Join(dir, "src"), "target": filepath.Join(dir, "dst")}
			for _, p := range paths {
				if err := os.WriteFile(p, []byte(filepath.Base(p)), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			f, err := os.Open(paths[open])
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(paths["source"], paths["target"]); err == nil {
				t.Fatal("os.Rename succeeded over an open handle, so this test holds nothing")
			}
			time.AfterFunc(100*time.Millisecond, func() { f.Close() })
			if err := Rename(paths["source"], paths["target"]); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(paths["target"]); err != nil || string(got) != "src" {
				t.Fatalf("target = %q, %v", got, err)
			}
		})
	}
}

func TestWriteFileWaitsForAReaderOfTheTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.addr")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { f.Close() })
	if err := WriteFile(path, 0o600, func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err }); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
		t.Fatalf("target = %q, %v", got, err)
	}
}
