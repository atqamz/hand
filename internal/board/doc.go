package board

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/atqamz/hand/internal/fsx"
)

const maxMarkdown = 1 << 20

var (
	errHidden  = errors.New("the Board does not show Hand's own files, dot files, backups/, cache/, luvus/, locks/ or projects/")
	errOutside = errors.New("this path leads outside the fleet folder, so the Board does not show it")
	errKind    = errors.New("the Board shows files and folders only")
	errLinked  = errors.New("this file has more than one hard link, so the Board does not show it; copy it to show it")
	errChanged = errors.New("this file changed while the Board opened it; reload the page")
	ownFolders = []string{"backups", "cache", "luvus", "locks", "projects"}
)

func hidden(rel string, dir bool) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	return slices.ContainsFunc(parts, func(p string) bool { return strings.HasPrefix(p, ".") }) ||
		len(parts) == 1 && !dir ||
		slices.ContainsFunc(ownFolders, func(f string) bool { return strings.EqualFold(f, parts[0]) })
}

func sharedHolds(home, shared, full string) bool {
	own, err := os.Stat(shared)
	if err != nil {
		return false
	}
	for dir := full; ; dir = filepath.Dir(dir) {
		if fi, err := os.Stat(dir); err == nil && os.SameFile(fi, own) {
			return true
		}
		if dir == home || dir == filepath.Dir(dir) {
			return false
		}
	}
}

func Resolve(home, shared, rel string) (root, real string, fi fs.FileInfo, err error) {
	if !filepath.IsAbs(home) || strings.ContainsAny(rel, "\\\x00") || slices.Contains(strings.Split(rel, "/"), "..") {
		return "", "", nil, errOutside
	}
	rel = path.Clean(rel)
	if hidden(rel, true) {
		return "", "", nil, errHidden
	}
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", "", nil, errOutside
	}
	if root, err = filepath.EvalSymlinks(home); err != nil {
		return "", "", nil, err
	}
	full, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return "", "", nil, err
	}
	if real, err = filepath.Rel(root, full); err != nil || !filepath.IsLocal(real) {
		return "", "", nil, errOutside
	}
	if fi, err = os.Lstat(full); err != nil {
		return "", "", nil, err
	}
	if !fi.Mode().IsRegular() && !fi.IsDir() {
		return "", "", nil, errKind
	}
	if hidden(real, fi.IsDir()) || sharedHolds(root, shared, full) {
		return "", "", nil, errHidden
	}
	if fi.Mode().IsRegular() {
		if n, err := fsx.Links(full); err != nil {
			return "", "", nil, err
		} else if n > 1 {
			return "", "", nil, errLinked
		}
	}
	return root, real, fi, nil
}

func openSame(home, shared, rel, root, real string) (*os.File, fs.FileInfo, error) {
	f, err := os.OpenInRoot(root, real)
	if err != nil {
		return nil, nil, err
	}
	got, err := f.Stat()
	if err == nil && got.Mode().IsRegular() {
		if n, lerr := fsx.FileLinks(f); lerr != nil {
			err = lerr
		} else if n > 1 {
			f.Close()
			return nil, nil, errLinked
		}
	}
	_, again, now, rerr := Resolve(home, shared, rel)
	if err != nil || rerr != nil || again != real || !os.SameFile(got, now) {
		f.Close()
		return nil, nil, errChanged
	}
	return f, got, nil
}

func isMarkdown(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".md" || ext == ".markdown"
}

func docKind(head []byte, sniffed string, size int64, name string) string {
	ext := strings.ToLower(path.Ext(name))
	_, image := imageExt[sniffed]
	text := textHead(head)
	switch m := media(sniffed, name); {
	case image && imageLike.MatchString(name):
		return "image"
	case m != "":
		return strings.SplitN(m, "/", 2)[0]
	case isPDF(head, name):
		return "pdf"
	case !text:
		return "binary"
	case isMarkdown(name) && size <= maxMarkdown:
		return "markdown"
	case isHTML(name):
		return "html"
	case ext == ".svg":
		return "svg"
	case ext == ".csv" || ext == ".tsv":
		return ext[1:]
	}
	return "text"
}

func docURL(base, rel string) string {
	return base + "/doc/" + (&url.URL{Path: rel}).EscapedPath()
}

func DocPage(home, shared, rel string) (string, error) {
	if _, _, _, err := Resolve(home, shared, rel); err != nil {
		return "", err
	}
	return docURL("", path.Clean(rel)), nil
}

func homeRel(home, p string) (string, bool) {
	if slices.Contains(strings.Split(filepath.ToSlash(p), "/"), "..") {
		return "", false
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		p = filepath.Join(user, rest)
	}
	if !filepath.IsAbs(p) && !strings.HasPrefix(p, "/") {
		return path.Clean(p), true
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return "", false
	}
	homes := []string{home}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		homes = append(homes, real)
	}
	for _, h := range homes {
		if rel, err := filepath.Rel(h, p); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}

func DocHref(home, shared, base, p string) string {
	_, href, _, _ := docLink(home, shared, base, p)
	return href
}

func docLink(home, shared, base, p string) (rel, href string, dir, ok bool) {
	hr, ok := homeRel(home, p)
	if !ok {
		return "", "", false, false
	}
	_, real, fi, err := Resolve(home, shared, hr)
	if err != nil {
		return "", "", false, false
	}
	return real, docURL(base, hr), fi.IsDir(), true
}

func (b *Board) linked(ds []Deliverable) []Deliverable {
	for i, d := range ds {
		if d.Kind == "file" {
			b.links.add(b.o.Home, d.Ref, false)
			ds[i].Href = DocHref(b.o.Home, b.o.Root, b.o.Base, d.Ref)
		}
	}
	return ds
}

type linkSet struct {
	mu    sync.Mutex
	paths map[string]bool
}

func (l *linkSet) add(home, p string, sized bool) {
	rel, ok := homeRel(home, p)
	if !ok {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.paths == nil {
		l.paths = map[string]bool{}
	}
	l.paths[rel] = l.paths[rel] || sized
}

func (b *Board) linkDigest() uint64 {
	b.links.mu.Lock()
	paths := maps.Clone(b.links.paths)
	b.links.mu.Unlock()
	var sum uint64
	for rel, sized := range paths {
		h := fnv.New64a()
		fi, err := os.Stat(filepath.Join(b.o.Home, filepath.FromSlash(rel)))
		switch {
		case err != nil:
			_, _ = fmt.Fprintf(h, "%s\x00missing", rel)
		case sized:
			_, _ = fmt.Fprintf(h, "%s\x00%d\x00%d", rel, fi.Mode().Type(), fi.Size())
		default:
			_, _ = fmt.Fprintf(h, "%s\x00%d", rel, fi.Mode().Type())
		}
		sum += h.Sum64()
	}
	return sum
}

const notText = "This file is not text, so the Board does not show it; download it to open it."

func openDoc(home, shared, rel string) (root, real string, f *os.File, fi fs.FileInfo, err error) {
	root, real, _, err = Resolve(home, shared, rel)
	if err == nil {
		f, fi, err = openSame(home, shared, rel, root, real)
	}
	return root, real, f, fi, err
}

func docRefusal(err error) (int, string) {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return http.StatusNotFound, "there is no file or folder at this path"
	case errors.Is(err, errChanged):
		return http.StatusConflict, err.Error()
	case errors.Is(err, errHidden), errors.Is(err, errOutside), errors.Is(err, errKind), errors.Is(err, errLinked):
		return http.StatusForbidden, err.Error()
	}
	return http.StatusForbidden, "the Board cannot read this path"
}

func readHead(f io.Reader) ([]byte, error) {
	head := make([]byte, headBytes)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return head[:n], nil
}
