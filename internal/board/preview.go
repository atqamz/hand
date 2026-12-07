package board

import (
	"bytes"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	sandbox   = "sandbox; default-src 'none'"
	pdfPolicy = "default-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"
)

var (
	mediaExt = map[string][]string{
		"video/mp4":  {".mp4", ".m4v"},
		"video/webm": {".webm"},
		"audio/mpeg": {".mp3"},
		"audio/wave": {".wav"},
		"audio/ogg":  {".ogg", ".oga", ".opus"},
	}
)

func media(sniffed, name string) string {
	if sniffed == "application/ogg" {
		sniffed = "audio/ogg"
	}
	if slices.Contains(mediaExt[sniffed], strings.ToLower(path.Ext(name))) {
		return sniffed
	}
	return ""
}

func isPDF(head []byte, name string) bool {
	return bytes.HasPrefix(head, []byte("%PDF-")) && strings.EqualFold(path.Ext(name), ".pdf")
}

func isHTML(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".html" || ext == ".htm"
}

func (b *Board) raw(w http.ResponseWriter, r *http.Request, f *os.File, fi fs.FileInfo, rel, sniffed string, head []byte) {
	name := path.Base(rel)
	h := w.Header()
	text := textHead(head)
	ctype, policy := "text/plain; charset=utf-8", sandbox
	_, image := imageExt[sniffed]
	frame := false
	switch {
	case image && imageLike.MatchString(name):
		ctype = sniffed
	case media(sniffed, name) != "":
		ctype = media(sniffed, name)
	case isPDF(head, name):
		ctype = "application/pdf"
		policy = pdfPolicy
		h.Set("X-Frame-Options", "SAMEORIGIN")
	case text && strings.EqualFold(path.Ext(name), ".svg"):
		ctype, policy = "image/svg+xml", sandbox+"; style-src 'unsafe-inline'"
	case text && isHTML(name):
		ctype, policy = "text/html; charset=utf-8", sandbox+"; style-src 'unsafe-inline'; img-src data:; frame-ancestors 'self'"
		h.Set("X-Frame-Options", "SAMEORIGIN")
		frame = r.URL.Query().Has("frame") && fi.Size() <= maxWhole
	case !text:
		ctype = "application/octet-stream"
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	h.Set("Content-Type", ctype)
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	if frame {
		if page, err := io.ReadAll(io.NewSectionReader(f, 0, fi.Size())); err == nil {
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b.inlineImages(page, rel)))
			return
		}
	}
	http.ServeContent(w, r, "", fi.ModTime(), f)
}
