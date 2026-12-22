package fsx

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

func MkdirBelow(base, dir string, perm fs.FileMode) error {
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return fmt.Errorf("fsx: %s is not below %s", dir, base)
	}
	if filepath.Dir(rel) != "." {
		if err := MkdirBelow(base, filepath.Dir(dir), perm); err != nil {
			return err
		}
	}
	err = os.Mkdir(dir, perm)
	if info, serr := os.Stat(dir); serr == nil && info.IsDir() {
		return nil
	}
	return err
}
