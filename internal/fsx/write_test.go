package fsx_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fsx"
)

func TestWriteFile(t *testing.T) {
	broken := errors.New("broken")
	for _, tc := range []struct {
		name, file, old string
		perm            fs.FileMode
		fail            error
	}{
		{name: "new private file", file: "a.json", perm: 0o600},
		{name: "new readable file", file: "a.json", perm: 0o644},
		{name: "replaces a file and its mode", file: "a.json", old: "old", perm: 0o600},
		{name: "name too long for a temp beside it", file: "a" + strings.Repeat("é", 124), perm: 0o600},
		{name: "failed write leaves nothing", file: "a.json", perm: 0o600, fail: broken},
		{name: "failed write keeps the old file", file: "a.json", old: "old", perm: 0o600, fail: broken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tc.file)
			if tc.old != "" {
				if err := os.WriteFile(path, []byte(tc.old), 0o666); err != nil {
					t.Fatal(err)
				}
			}
			err := fsx.WriteFile(path, tc.perm, func(w io.Writer) error {
				temp := filepath.Base(w.(*os.File).Name())
				if len(tc.file) < 200 && (!strings.HasPrefix(temp, "."+tc.file+"-") || !strings.HasSuffix(temp, ".tmp")) {
					t.Errorf("temp file is %q, which no sweep or filter finds", temp)
				}
				if _, err := io.WriteString(w, "new"); err != nil {
					return err
				}
				return tc.fail
			})
			if !errors.Is(err, tc.fail) {
				t.Fatalf("WriteFile = %v, want %v", err, tc.fail)
			}
			want, names := "new", []string{tc.file}
			if tc.fail != nil {
				want = tc.old
				if tc.old == "" {
					names = nil
				}
			}
			des, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			var left []string
			for _, de := range des {
				left = append(left, de.Name())
			}
			if !slices.Equal(left, names) {
				t.Fatalf("folder holds %q, want %q", left, names)
			}
			if names == nil {
				return
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != want {
				t.Fatalf("target = %q, %v; want %q", got, err, want)
			}
			if info, err := os.Stat(path); runtime.GOOS != "windows" && tc.fail == nil && (err != nil || info.Mode().Perm() != tc.perm) {
				t.Fatalf("mode = %v, %v; want %v", info.Mode().Perm(), err, tc.perm)
			}
		})
	}
}

func TestWriteFileCreatesNoFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	err := fsx.WriteFile(filepath.Join(dir, "a"), 0o600, func(io.Writer) error { return nil })
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("WriteFile into a missing folder = %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("WriteFile made the folder: %v", err)
	}
}
