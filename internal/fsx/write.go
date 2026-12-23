package fsx

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var chmod = (*os.File).Chmod

func WriteFile(path string, perm fs.FileMode, write func(io.Writer) error) error {
	base := filepath.Base(path)
	if len(base) > 200 {
		base = strings.ToValidUTF8(base[:200], "")
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+base+"-*.tmp")
	if err != nil {
		return err
	}
	err = write(f)
	if err == nil {
		if err = chmod(f, perm); perm == 0o600 && (errors.Is(err, fs.ErrPermission) || errors.Is(err, errors.ErrUnsupported)) {
			err = nil
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
