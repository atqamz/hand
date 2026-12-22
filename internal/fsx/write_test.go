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
	broken, renaming := errors.New("broken"), errors.New("renaming")
	for _, tc := range []struct {
		name, file, old   string
		perm              fs.FileMode
		fail, chmod, want error
	}{
		{name: "new private file", file: "a.json", perm: 0o600},
		{name: "new readable file", file: "a.json", perm: 0o644},
		{name: "replaces a file and its mode", file: "a.json", old: "old", perm: 0o600},
		{name: "name too long for a temp beside it", file: "a" + strings.Repeat("é", 124), perm: 0o600},
		{name: "failed write leaves nothing", file: "a.json", perm: 0o600, fail: broken, want: broken},
		{name: "failed write keeps the old file", file: "a.json", old: "old", perm: 0o600, fail: broken, want: broken},
		{name: "failed rename leaves nothing", file: strings.Repeat("a", 300), perm: 0o600, want: renaming},
		{name: "private file where chmod is not permitted", file: "a.json", perm: 0o600, chmod: fs.ErrPermission},
		{name: "private file where chmod is not supported", file: "a.json", perm: 0o600, chmod: errors.ErrUnsupported},
		{name: "private file where chmod fails otherwise", file: "a.json", perm: 0o600, chmod: broken, want: broken},
		{name: "readable file where chmod is not supported", file: "a.json", perm: 0o644, chmod: errors.ErrUnsupported, want: errors.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tc.file)
			if tc.old != "" {
				if err := os.WriteFile(path, []byte(tc.old), 0o666); err != nil {
					t.Fatal(err)
				}
			}
			if tc.chmod != nil {
				real := *fsx.Chmod
				*fsx.Chmod = func(*os.File, fs.FileMode) error { return tc.chmod }
				t.Cleanup(func() { *fsx.Chmod = real })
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
			if renamed := new(*os.LinkError); !errors.Is(err, tc.want) && (tc.want != renaming || !errors.As(err, renamed)) {
				t.Fatalf("WriteFile = %v, want %v", err, tc.want)
			}
			want, names := "new", []string{tc.file}
			if tc.want != nil {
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
			if info, err := os.Stat(path); runtime.GOOS != "windows" && tc.want == nil && (err != nil || info.Mode().Perm() != tc.perm) {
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
