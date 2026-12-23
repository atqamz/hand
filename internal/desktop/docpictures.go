package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/atqamz/hand/internal/desktop/kit"
)

type docPicture struct {
	bmp    *ui.Bitmap
	w, h   float32
	rel    string
	key    string
	boxes  map[string]float32
	near   bool
	seen   bool
	stale  bool
	failed bool
	at     int64
}

type pictureSize struct {
	w, h float32
	rel  string
}

var (
	pictureLead = regexp.MustCompile(`^[ \t>]*(?:(?:[-*+]|[0-9]{1,9}[.)])[ \t]+)?(?:\[[ xX]\][ \t]+)?$`)
	pictureName = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|bmp|svg)$`)
)

func localPicture(dest string) (string, bool) {
	u, err := url.Parse(dest)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") ||
		strings.ContainsAny(u.Path, "\\\x00") {
		return "", false
	}
	return u.Path, true
}

func pictureCandidates(doc, dest string) (out []string) {
	p, ok := localPicture(dest)
	if !ok {
		return nil
	}
	for _, rel := range []string{path.Join(path.Dir(doc), p), path.Clean(p)} {
		if rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") && !slices.Contains(out, rel) {
			out = append(out, rel)
		}
	}
	return out
}

func documentPictures(src string) string {
	if !strings.Contains(src, "![") {
		return src
	}
	type edit struct {
		from, to int
		text     string
	}
	var edits []edit
	d := parser.Parse(src)
	for i := range d.Len() {
		kind := d.Block(i).Kind
		in := d.Inlines(i)
		linkEnd := 0
		for k, n := range in {
			if n.Kind == parser.Link {
				linkEnd = max(linkEnd, n.Next)
			}
			if n.Kind != parser.Image || n.Start < 0 || n.End > len(src) || !strings.HasPrefix(src[n.Start:n.End], "![") {
				continue
			}
			name := parser.PlainText(in[k+1 : n.Next])
			if name == "" {
				p := n.Dest
				if u, err := url.Parse(n.Dest); err == nil && u.Path != "" {
					p = u.Path
				}
				name = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, `*`, `\*`, `_`, `\_`, "`", "\\`", `<`, `\<`).Replace(path.Base(p))
			}
			if k < linkEnd {
				edits = append(edits, edit{n.Start, n.End, name})
				continue
			}
			from := strings.LastIndexByte(src[:n.Start], '\n') + 1
			to := len(src)
			if j := strings.IndexByte(src[n.End:], '\n'); j >= 0 {
				to = n.End + j
			}
			lead := src[from:n.Start]
			_, local := localPicture(n.Dest)
			rest := strings.TrimSpace(src[n.End:to])
			if local && kind == parser.Paragraph && pictureLead.MatchString(lead) && (rest == "" || rest == `\`) {
				gap := ""
				if at := strings.LastIndexByte(lead, '>'); at >= 0 {
					gap = lead[:at+1]
				}
				if strings.Trim(lead, " \t>") == "" {
					edits = append(edits, edit{from, from, gap + "\n"})
				}
				edits = append(edits, edit{n.End, to, "\n" + gap})
				continue
			}
			if parser.PlainText(in[k+1:n.Next]) == "" {
				edits = append(edits, edit{n.Start, n.Start + 2, "[" + name})
			} else {
				edits = append(edits, edit{n.Start, n.Start + 1, ""})
			}
		}
	}
	slices.SortStableFunc(edits, func(a, b edit) int { return a.from - b.from })
	var out strings.Builder
	done := 0
	for _, e := range edits {
		if e.from < done {
			continue
		}
		out.WriteString(src[done:e.from])
		out.WriteString(e.text)
		done = e.to
	}
	out.WriteString(src[done:])
	return out.String()
}

func (a *App) documentMarkdown(c *ui.Context, view func(*ui.Context)) {
	if a.docShownFrom != a.doc.body {
		a.docShownFrom, a.docShown = a.doc.body, documentPictures(shownText(a.doc.body))
	}
	for _, st := range a.docPics {
		st.near, st.seen = st.seen, false
	}
	if strings.Contains(a.docShown, "![") {
		a.md.Block = a.pictureBlock
	}
	view(c)
	a.md.Block = nil
}

func (a *App) pictureBlock(c *ui.Context, d *parser.Document, i int) bool {
	if d.Block(i).Kind != parser.Paragraph {
		return false
	}
	in := d.Inlines(i)
	var pics []int
	for k := 0; k < len(in); k = in[k].Next {
		switch in[k].Kind {
		case parser.Image:
			pics = append(pics, k)
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(in[k].Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	for _, k := range pics {
		a.docFigure(c, fmt.Sprintf("docpic:%d:%d", i, k), parser.PlainText(in[k+1:in[k].Next]), in[k].Dest)
	}
	return len(pics) > 0
}

func (a *App) docFigure(c *ui.Context, key, caption, dest string) {
	k := kit.ColorsFor(c.Theme().Dark)
	cands := pictureCandidates(a.Ref, dest)
	var st *docPicture
	if len(cands) > 0 {
		id := strings.Join(cands, "\x00")
		if st = a.docPics[id]; st == nil {
			if a.docPics == nil {
				a.docPics = map[string]*docPicture{}
			}
			st = &docPicture{key: a.Fleet.ID + "\x00" + id, boxes: map[string]float32{}}
			if s, ok := a.docSizes[st.key]; ok {
				st.w, st.h, st.rel = s.w, s.h, s.rel
			}
			a.docPics[id] = st
		}
	}
	rel, name := dest, caption
	if len(cands) > 0 {
		rel = cands[0]
	}
	if st != nil && st.rel != "" {
		rel = st.rel
	}
	box := ui.Column(c.Key(key)).AlignSelf(ui.Stretch).MinWidth(0)
	if st != nil {
		r := box.Bounds()
		_, h := c.Size()
		if r.W <= 0 && r.H <= 0 {
			c.Services().Invalidate()
		}
		near := (r.W > 0 || r.H > 0) && r.Y < 2*float32(h) && r.Y+r.H > -float32(h)
		st.near, st.seen = st.near || near, st.seen || near
		if was := st.boxes[key]; was > 0 && r.H > 0 && r.H != was && r.Y < a.viewerTop {
			a.viewerScroll.Y += r.H - was
			c.Services().Invalidate()
		}
		if r.H > 0 {
			st.boxes[key] = r.H
		}
		if near && (st.bmp == nil || st.stale) && (!st.failed || a.now().Unix()-st.at > int64(shotRetry.Seconds())) {
			a.loadDocPicture(st, cands)
		}
	}
	box.Children(func() {
		if st != nil && st.w > 0 && !st.failed {
			if kit.DocFigure(c, k, key+":picture", st.bmp, st.w, st.h, caption) && len(cands) > 0 {
				a.OpenDoc(rel)
			}
			return
		}
		meta := rel
		if name == "" {
			name = path.Base(rel)
		}
		if st != nil && !st.failed {
			meta = "Loading…"
		}
		if kit.SentFile(c, k, key+":file", "IMG", name, meta, false) && len(cands) > 0 {
			a.OpenDoc(rel)
		}
	})
}

func (a *App) docPictureHeld() (pix int) {
	for _, st := range a.docPics {
		if st.bmp != nil {
			pix += int(st.w * st.h)
		}
	}
	return pix
}

func (a *App) loadDocPicture(st *docPicture, cands []string) {
	if a.docPicBusy || a.Model == nil || a.Fleet.ID == "" {
		return
	}
	room := shotBudget
	for _, o := range a.docPics {
		if o != st && o.near && o.bmp != nil {
			room -= int(o.w * o.h)
		}
	}
	if room <= 0 {
		st.failed, st.at = true, a.now().Unix()
		return
	}
	a.docPicBusy, st.stale = true, false
	gen, fleet, model, timeout := a.docPicGen, a.Fleet.ID, a.Model, a.pollTimeout()
	a.offload(func() func() {
		ctx, cancel := context.WithTimeout(a.Context, timeout)
		defer cancel()
		var b []byte
		var err error
		var rel string
		for _, rel = range cands {
			if b, err = model.DocBytes(ctx, fleet, rel); !noSuchFile(err) {
				break
			}
		}
		var bmp *ui.Bitmap
		if err == nil {
			bmp, _ = shotDecode(b, min(int64(room), docPixelsMax))
		}
		return func() {
			if gen != a.docPicGen {
				return
			}
			a.docPicBusy = false
			if err == nil {
				st.rel = rel
			}
			w, h := ui.ImageSize(bmp)
			if bmp == nil || w <= 0 || h <= 0 {
				if st.bmp == nil || err == nil || noSuchFile(err) {
					st.bmp, st.failed, st.at = nil, true, a.now().Unix()
					delete(a.docSizes, st.key)
				}
				return
			}
			st.bmp = nil
			for _, o := range a.docPics {
				if a.docPictureHeld()+int(w*h) <= shotBudget {
					break
				}
				if !o.near {
					o.bmp = nil
				}
			}
			st.bmp, st.w, st.h, st.failed = bmp, w, h, false
			if a.docSizes == nil {
				a.docSizes = map[string]pictureSize{}
			}
			a.docSizes[st.key] = pictureSize{w, h, st.rel}
		}
	})
}

func noSuchFile(err error) bool {
	var api *APIError
	return errors.As(err, &api) && api.Status == http.StatusNotFound
}

func (a *App) rereadDocPictures() {
	for _, st := range a.docPics {
		st.stale, st.failed = true, false
	}
}

func (a *App) resetDocPictures() {
	a.docPics, a.docPicBusy, a.docShownFrom, a.docShown = nil, false, "", ""
	a.docPicGen++
}

func (a *App) openPictureLink(dest string) bool {
	p, ok := localPicture(dest)
	if !ok || !pictureName.MatchString(p) {
		return false
	}
	cands := pictureCandidates(a.Ref, dest)
	switch {
	case len(cands) == 0:
		return false
	case len(cands) == 1 || a.Model == nil:
		a.OpenDoc(cands[0])
		return true
	}
	op, fleet, model, timeout := a.docOp, a.Fleet.ID, a.Model, a.pollTimeout()
	a.offload(func() func() {
		ctx, cancel := context.WithTimeout(a.Context, timeout)
		defer cancel()
		_, err := model.Doc(ctx, fleet, cands[0], 1)
		return func() {
			if op != a.docOp || fleet != a.Fleet.ID {
				return
			}
			if noSuchFile(err) {
				a.OpenDoc(cands[1])
				return
			}
			a.OpenDoc(cands[0])
		}
	})
	return true
}
