package board

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/fsx"
)

const folderPage = 500

type item struct {
	name, key string
	dir, link bool
}

func order(x, y item) int {
	if x.dir != y.dir {
		if x.dir {
			return -1
		}
		return 1
	}
	if c := strings.Compare(x.key, y.key); c != 0 {
		return c
	}
	return strings.Compare(x.name, y.name)
}

func readItems(f *os.File) []item {
	var items []item
	for {
		batch, err := f.ReadDir(1024)
		for _, d := range batch {
			if !strings.HasPrefix(d.Name(), ".") {
				items = append(items, item{d.Name(), strings.ToLower(d.Name()), d.IsDir(), d.Type()&fs.ModeSymlink != 0})
			}
		}
		if err != nil {
			break
		}
	}
	slices.SortFunc(items, order)
	return items
}

func whyRefused(err error) string {
	switch {
	case errors.Is(err, errOutside):
		return "leads outside the fleet folder"
	case errors.Is(err, errHidden):
		return "points at a file the Board never shows"
	case errors.Is(err, errKind):
		return "points at something that is not a file or folder"
	case errors.Is(err, errLinked):
		return "has more than one hard link"
	case errors.Is(err, fs.ErrNotExist):
		return "points at nothing"
	}
	return "cannot be read"
}

type member struct {
	name, kind, refused, at string
	dir, image, link        bool
	size                    int64
}

func (b *Board) members(root, real string, f *os.File, rel string, page int) (out []member, at, pages, total int) {
	items := readItems(f)
	pages = max(1, (len(items)+folderPage-1)/folderPage)
	at = min(max(page, 1), pages)
	lo, hi := (at-1)*folderPage, min(at*folderPage, len(items))
	rt, err := os.OpenRoot(root)
	if err == nil {
		defer rt.Close()
	}
	out = make([]member, 0, hi-lo)
	for _, it := range items[lo:hi] {
		m := member{name: it.name, dir: it.dir, kind: "DIR", size: -1}
		switch {
		case it.link:
			m.kind, m.link = "LINK", true
			_, _, fi, err := Resolve(b.o.Home, b.o.Root, rel+"/"+it.name)
			if err != nil {
				m.refused = whyRefused(err)
				out = append(out, m)
				continue
			}
			m.dir = fi.IsDir()
			m.image = !m.dir && imageLike.MatchString(it.name)
		case !it.dir:
			m.kind, m.image = fileKind(it.name), imageLike.MatchString(it.name)
			if n, err := fsx.Links(filepath.Join(root, real, it.name)); err == nil && n > 1 {
				m.refused, m.image = whyRefused(errLinked), false
				out = append(out, m)
				continue
			}
		}
		if rt != nil {
			if info, err := rt.Lstat(filepath.Join(real, it.name)); err == nil {
				m.at = info.ModTime().UTC().Format(time.RFC3339)
				if info.Mode().IsRegular() {
					m.size = info.Size()
				}
			}
		}
		out = append(out, m)
	}
	return out, at, pages, len(items)
}

func (b *Board) neighbours(rel string, images bool) (prev, next string, page int) {
	dir, name := path.Split(rel)
	root, real, fi, err := Resolve(b.o.Home, b.o.Root, path.Clean(dir))
	if err != nil || !fi.IsDir() {
		return "", "", 1
	}
	d, err := os.OpenInRoot(root, filepath.FromSlash(real))
	if err != nil {
		return "", "", 1
	}
	defer d.Close()
	items := readItems(d)
	i := slices.IndexFunc(items, func(it item) bool { return it.name == name })
	if i < 0 {
		return "", "", 1
	}
	pick := func(from, by int) string {
		for j := from; j >= 0 && j < len(items); j += by {
			it := items[j]
			if it.dir || images && !imageLike.MatchString(it.name) {
				continue
			}
			if _, _, fi, err := Resolve(b.o.Home, b.o.Root, dir+it.name); err != nil || fi.IsDir() {
				continue
			}
			return it.name
		}
		return ""
	}
	return pick(i-1, -1), pick(i+1, 1), i/folderPage + 1
}
