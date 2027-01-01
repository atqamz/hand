package transfer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/atqamz/hand/internal/fsx"
)

const Piece = 256 << 10

var (
	ErrRefused = errors.New("not taken")
	ErrDamaged = errors.New("the bytes that arrived are not the file that was described")
	ErrExists  = errors.New("another file already has this name")
)

func refuse(why string) error { return fmt.Errorf("%w: %s", ErrRefused, why) }

func Reason(err error) string { return strings.TrimPrefix(err.Error(), ErrRefused.Error()+": ") }

func openBelow(home, rel string) (*os.File, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer func() { root.Close() }()
	dir, name := path.Split(rel)
	for _, step := range strings.Split(strings.Trim(dir, "/"), "/") {
		if step == "" {
			continue
		}
		was, err := root.Lstat(step)
		if err != nil {
			return nil, err
		}
		if !was.IsDir() {
			return nil, refuse("a folder on its path is a link")
		}
		next, err := root.OpenRoot(step)
		if err != nil {
			return nil, err
		}
		root.Close()
		root = next
		if now, err := root.Stat("."); err != nil || !os.SameFile(was, now) {
			return nil, refuse("a folder on its path changed while it was opened")
		}
	}
	was, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	switch {
	case was.IsDir():
		return nil, refuse("it is a folder; name each file in it")
	case was.Mode()&fs.ModeSymlink != 0:
		return nil, refuse("it is a link")
	case !was.Mode().IsRegular():
		return nil, refuse("it is not a regular file")
	}
	f, err := root.OpenFile(name, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return nil, err
	}
	now, err := f.Stat()
	if err == nil && (!now.Mode().IsRegular() || !os.SameFile(was, now)) {
		err = refuse("it changed while it was opened")
	}
	if err == nil {
		var n uint64
		if n, err = fsx.FileLinks(f); err == nil && n > 1 {
			err = refuse("it has a second hard link; copy it and name the copy")
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func Open(home, rel string) (*os.File, error) {
	f, err := openBelow(home, rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, refuse("there is no such file")
	case errors.Is(err, fs.ErrPermission):
		return nil, refuse("it may not be read")
	}
	return f, err
}

func Read(f *os.File, limit int64, to io.Writer) (sum string, size int64, err error) {
	before, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if before.Size() > limit {
		return "", 0, refuse(fmt.Sprintf("it is larger than %d MiB", limit>>20))
	}
	h := sha256.New()
	size, err = io.Copy(io.MultiWriter(h, to), io.LimitReader(f, limit+1))
	if err != nil {
		return "", 0, err
	}
	after, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if size != before.Size() || after.Size() != size || !after.ModTime().Equal(before.ModTime()) {
		return "", 0, refuse("it changed while it was read; report it again once it is finished")
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

func partName(sum string) string { return "." + sum + ".part" }

func below(home, dir string) (*os.Root, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return root.OpenRoot(dir)
}

func Has(home, dir, name, sum string, size int64) bool {
	root, err := os.OpenRoot(home)
	if err != nil {
		return false
	}
	defer root.Close()
	got, n, err := hashIn(root, path.Join(dir, name), size)
	return err == nil && got == sum && n == size
}

func Drop(home, dir, sum string) error {
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(path.Join(dir, partName(sum))); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func Append(home, dir, sum string, size, offset int64, from io.Reader) (have int64, err error) {
	root, err := below(home, dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	f, err := root.OpenFile(partName(sum), os.O_RDWR|os.O_CREATE|openFlags, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, refuse("its partial file is not a regular file")
	}
	if n, err := fsx.FileLinks(f); err != nil {
		return 0, err
	} else if n > 1 {
		f.Close()
		return 0, errors.Join(refuse("its partial file has a second hard link"), root.Remove(partName(sum)))
	}
	if have = info.Size(); have > size {
		have = 0
		if err := f.Truncate(0); err != nil {
			return 0, err
		}
	}
	if offset != have {
		return have, nil
	}
	n, err := io.Copy(io.NewOffsetWriter(f, have), io.LimitReader(from, size-have))
	have += n
	if err != nil {
		return have, errors.Join(err, f.Truncate(have))
	}
	return have, f.Sync()
}

func Finish(home, dir, name, sum string, size int64) error {
	root, err := below(home, dir)
	if err != nil {
		return err
	}
	defer root.Close()
	part := partName(sum)
	got, n, err := hashIn(root, part, size)
	if err != nil {
		return err
	}
	if got != sum || n != size {
		return errors.Join(ErrDamaged, root.Remove(part))
	}
	err = root.Link(part, name)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		if _, serr := root.Lstat(name); errors.Is(serr, fs.ErrNotExist) {
			return root.Rename(part, name)
		}
	}
	if err != nil {
		if _, serr := root.Lstat(name); serr != nil {
			return err
		}
		if got, n, err := hashIn(root, name, size); err != nil || got != sum || n != size {
			return errors.Join(ErrExists, root.Remove(part))
		}
	}
	return root.Remove(part)
}

func hashIn(root *os.Root, name string, size int64) (string, int64, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, refuse("it is not a regular file")
	}
	f, err := root.OpenFile(name, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, size+1))
	return hex.EncodeToString(h.Sum(nil)), n, err
}
