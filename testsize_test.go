package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoTestFileIsOver64KB(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != "." && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if n := len(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))); n > 64<<10 {
			t.Errorf("%s is %d bytes, over 64 KB: split it by topic", path, n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
