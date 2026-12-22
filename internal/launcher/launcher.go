package launcher

import (
	"bytes"
	"io"
	"os"
	"path/filepath"

	"github.com/atqamz/hand/internal/fsx"
)

type State string

const (
	OK        State = "ok"
	Missing   State = "missing"
	Elsewhere State = "elsewhere"
	Foreign   State = "foreign"
)

func put(path string, want []byte) (bool, error) {
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, want) {
		return false, nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	if err := fsx.WriteFile(path, 0o644, func(w io.Writer) error { _, err := w.Write(want); return err }); err != nil {
		return false, err
	}
	return true, nil
}
