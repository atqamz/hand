package desktop

import (
	"bytes"
	"context"
	"errors"
	"image"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/atqamz/hand/internal/gstreamer"
)

const (
	docPixelsMax = 36 << 20
	docTooLarge  = "This picture is larger than this window reads."
)

const docCannot = " cannot be shown in this window."

const notText = "This window cannot show this file."

type docState struct {
	linkSrc   string
	linkFleet string
	linkGen   int
	linkCands []string
	links     map[int][]kit.TextLink

	path     string
	page     int
	from     int
	froms    []int
	shown    []int
	err      string
	refused  bool
	conflict bool
	lost     string
	wait     retryWait

	doc    Doc
	ok     bool
	reread bool
	window DocWindow
	body   string
	image  *ui.Bitmap
	row    string
	table  *docTable

	findSource bool
	jump       func()
	followed   bool

	open      string
	missing   gstreamer.Missing
	saved     string
	savedSize int64

	note      string
	said      string
	noteBad   bool
	copying   bool
	saving    bool
	clip      string
	clipReady bool

	find        docFind
	follow      docFollow
	srcLines    []string
	mark        int
	scrollMark  bool
	scrollSeq   int
	scrollArmed int
	scrollFrom  float32
	lineIn      string
	lineNote    string
	lineBad     bool
	findSaid    string
	lineSaid    string
	focusFind   bool
	navGen      int

	checking    bool
	seen        Doc
	changed     bool
	changedSaid bool
}

type docEnv struct {
	openAudio func([]byte) (AudioPlayer, error)
	web       bool
	source    bool
	keep      bool
	openable  bool
	file      string
	parts     func(name string) gstreamer.Missing
}

type docRead struct {
	player AudioPlayer
	frame  *DocFrame
	keep   bool
	doc    Doc
	window DocWindow
	body   string
	image  *ui.Bitmap
	row    string
	table  *docTable
	err    error

	open    string
	missing gstreamer.Missing
}

var docKindNouns = map[string]string{
	"pdf": "A PDF", "html": "An HTML page", "svg": "An SVG picture", "video": "A video", "audio": "An audio file",
}

func readDoc(ctx context.Context, m ReadModel, fleet string, req docState, env docEnv) docRead {
	var r docRead
	r.doc = req.doc
	if !req.ok {
		if r.doc, r.err = m.Doc(ctx, fleet, req.path, req.page); r.err != nil {
			return r
		}
	}
	d := r.doc
	if req.reread && docDiffers(req.doc, d) {
		env.keep = false
	}
	switch {
	case !env.openable || d.Kind == "folder":
	case env.file != "":
		r.open = openableFile(env.file)
	default:
		r.open = openLabelOf(d.Name)
	}
	switch d.Kind {
	case "folder":
	case "markdown":
		b, err := m.DocBytes(ctx, fleet, req.path)
		switch {
		case err != nil:
			r.err = err
		case !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0:
			r.row = notText
		default:
			r.body = string(b)
		}
	case "text":
		r.window, r.err = readWindow(ctx, m, fleet, req)
	case "image":
		if d.Size > docRawMax {
			r.row = docTooLarge
			break
		}
		b, err := m.DocBytes(ctx, fleet, req.path)
		if err != nil {
			r.err = err
			break
		}
		r.image, r.row = drawBitmap(b, docPixelsMax)
	case "binary":
		r.row = notText
	case "csv", "tsv":
		r.table, r.err = readTable(ctx, m, fleet, req.path, d.Kind)
	case "html":
		if r.window, r.err = readWindow(ctx, m, fleet, req); r.err != nil {
			break
		}
		switch {
		case !env.web:
			r.row = docKindNouns[d.Kind] + docCannot
		case env.source:
		case env.keep:
			r.keep = true
		default:
			var f DocFrame
			if f, r.err = m.(DocFramer).DocFrame(ctx, fleet, req.path); r.err == nil {
				f.URL += "&frame"
				r.frame = &f
			}
		}
	case "audio":
		switch {
		case env.keep:
			r.keep = true
		case d.Size > docRawMax:
			r.row = audioTooLarge
		default:
			var b []byte
			if b, r.err = m.DocBytes(ctx, fleet, req.path); r.err == nil {
				r.player, r.row = openedAudio(env.openAudio, b)
			}
		}
	case "pdf", "video":
		switch {
		case !env.web:
			r.row = docKindNouns[d.Kind] + docCannot
		case env.keep:
			r.keep = true
		default:
			var f DocFrame
			if f, r.err = m.(DocFramer).DocFrame(ctx, fleet, req.path); r.err == nil {
				f.Kind = d.Kind
				r.frame = &f
			}
			if d.Kind == "video" && env.parts != nil {
				if r.missing = env.parts(d.Name); len(r.missing.Packages) > 0 {
					r.frame = nil
				}
			}
		}
	default:
		noun, ok := docKindNouns[d.Kind]
		if !ok {
			noun = "This file"
		}
		r.row = noun + docCannot
	}
	return r
}

func readWindow(ctx context.Context, m ReadModel, fleet string, req docState) (DocWindow, error) {
	w, err := m.DocWindow(ctx, fleet, req.path, req.from)
	if req.reread && req.from > 1 && isBadRequest(err) {
		return m.DocWindow(ctx, fleet, req.path, 1)
	}
	return w, err
}

func drawBitmap(b []byte, most int64) (*ui.Bitmap, string) {
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil && int64(cfg.Width)*int64(cfg.Height) > most {
		return nil, docTooLarge
	}
	bmp, err := ui.DecodeBitmap(b)
	if err != nil {
		return nil, "This picture could not be drawn here."
	}
	return bmp, ""
}

func docRefusal(err error) *APIError {
	var api *APIError
	if errors.As(err, &api) && (api.Status == http.StatusForbidden && api.Code == "forbidden" ||
		api.Status == http.StatusNotFound && api.Code == "not_found" ||
		api.Status == http.StatusConflict && api.Code == "conflict") {
		return api
	}
	return nil
}

const recentDocsMax = 20

func (a *App) OpenDoc(rel string) { a.showDoc(rel, 1, true) }

func (a *App) rememberDoc(rel string) {
	if rel == "" {
		return
	}
	out := make([]string, 0, min(len(a.recentDocs)+1, recentDocsMax))
	out = append(out, rel)
	for _, p := range a.recentDocs {
		if p != rel && len(out) < recentDocsMax {
			out = append(out, p)
		}
	}
	a.recentDocs = out
}

func (a *App) forgetDoc(rel string) {
	if rel == "" {
		return
	}
	out := make([]string, 0, len(a.recentDocs))
	for _, p := range a.recentDocs {
		if p != rel {
			out = append(out, p)
		}
	}
	a.recentDocs = out
}

func (a *App) showDoc(rel string, page int, push bool) {
	if rel == "" || a.Fleet.ID == "" {
		return
	}
	if a.Screen == DocScreen && a.Ref == rel && a.doc.page == page {
		return
	}
	if isBase(a.Screen) {
		if a.Screen == PhoneScreen {
			a.resetPhone()
		}
		a.base = a.Screen
		a.tabFor = ""
	}
	a.viewerFocus = true
	if push && !isBase(a.Screen) {
		a.pushBack()
	}
	_, _, stop := a.nextLoad()
	stop()
	a.releaseMedia()
	a.Screen, a.Ref, a.pageReport, a.scrollTo = DocScreen, rel, "", ""
	a.pageTarget, a.pageTargetOK, a.pageTargetNeed = Report{}, false, pageTargetSettled
	a.pageTargetGen++
	a.viewerScroll, a.asideScroll, a.restore = ui.ScrollState{}, ui.ScrollState{}, scrollMemo{}
	a.docOp++
	a.resetDocPictures()
	a.doc = docState{path: rel, page: page, from: 1}
	a.loadDoc()
}

func (a *App) settleMedia(r docRead) {
	rel := a.Ref
	switch {
	case r.keep:
	case r.player != nil:
		a.releaseMedia()
		a.au = audioState{path: rel, player: r.player}
	case r.frame != nil:
		a.releaseMedia()
		a.openWeb(rel, docKindNouns[a.doc.doc.Kind], *r.frame)
	default:
		a.releaseMedia()
	}
}

func (a *App) resetDoc() {
	a.releaseMedia()
	a.docGen++
	a.docOp++
	if a.docCancel != nil {
		a.docCancel()
		a.docCancel = nil
	}
	a.doc = docState{}
	a.resetDocPictures()
}

func (a *App) reloadDoc() {
	if a.Screen != DocScreen {
		return
	}
	a.doc.reread = a.doc.reread || a.doc.ok
	a.rereadDocPictures()
	a.loadDoc()
}

func (a *App) checkDoc() {
	st := &a.doc
	if a.Screen != DocScreen || !st.ok || st.err != "" || st.changed || st.checking || a.docCancel != nil {
		return
	}
	st.checking = true
	gen, op, model, fleet, rel, page := a.docGen, a.docOp, a.Model, a.Fleet.ID, a.Ref, st.page
	held, followed, timeout := st.doc, st.followed, a.pollTimeout()
	var left DocWindow
	if followed && held.Kind == "text" {
		left = st.window
		left.Lines = slices.Clone(left.Lines)
		timeout = findTimeout
	}
	ctx, cancel := context.WithTimeout(a.Context, timeout)
	a.offload(func() func() {
		d, err := model.Doc(ctx, fleet, rel, page)
		same := false
		if err == nil && len(left.Lines) > 0 && held.Kind == d.Kind && held.Size <= d.Size && docDiffers(held, d) {
			same, err = stillHolds(ctx, model, fleet, rel, left)
		}
		cancel()
		return func() {
			st := &a.doc
			if a.docGen != gen || !a.docGuard(op, rel, fleet) {
				return
			}
			st.checking = false
			switch {
			case st.follow.on:
				if err == nil {
					st.seen = d
				}
			case st.followed != followed, len(left.Lines) > 0 && (st.jump != nil || !reflect.DeepEqual(st.window, left)):
			case err != nil:
				st.changed = docRefusal(err) != nil
			case same:
				st.doc.At, st.doc.Size = d.At, d.Size
			default:
				st.changed = docDiffers(st.doc, d)
			}
		}
	})
}

func stillHolds(ctx context.Context, m ReadModel, fleet, path string, left DocWindow) (bool, error) {
	from, rest := left.From, left.Lines
	for {
		w, err := m.DocWindow(ctx, fleet, path, from)
		if isBadRequest(err) {
			return false, nil
		}
		if err != nil || len(w.Lines) > len(rest) || !slices.Equal(w.Lines, rest[:len(w.Lines)]) {
			return false, err
		}
		rest = rest[len(w.Lines):]
		if w.Next == 0 {
			return len(rest) == 0, nil
		}
		from = w.Next
	}
}

func docDiffers(held, now Doc) bool {
	return held.Kind != now.Kind || held.At != now.At || held.Size != now.Size || held.Total != now.Total ||
		!reflect.DeepEqual(held.Entries, now.Entries)
}

func (a *App) reloadChangedDoc() {
	a.viewerFocus = true
	a.reloadDoc()
}

func (a *App) loadDoc() {
	if a.Model == nil || a.Fleet.ID == "" || a.Screen != DocScreen {
		return
	}
	if a.docCancel != nil {
		a.docCancel()
	}
	a.docGen++
	a.doc.checking = false
	gen, model, fleet, post := a.docGen, a.Model, a.Fleet.ID, a.Post
	req := a.doc
	req.ok = req.ok && !req.reread
	a.doc.err, a.doc.refused, a.doc.conflict = "", false, false
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	a.docCancel = cancel
	env := docEnv{openAudio: a.audioOpener(), web: a.webReady(), source: a.sourceShown(),
		keep:     a.audioHeld(a.Ref) || a.web.path == a.Ref && a.web.notice == "",
		openable: a.OpenFile != nil, file: a.localDocFile(), parts: a.VideoParts}
	apply := func(r docRead) {
		if a.docGen != gen || a.Fleet.ID != fleet || a.closed {
			if r.player != nil {
				r.player.Close()
			}
			return
		}
		a.docCancel = nil
		st := &a.doc
		st.lost = ""
		if r.err != nil {
			var answered *APIError
			if st.ok && !errors.As(r.err, &answered) {
				st.lost = friendly(r.err)
				a.backOff(&st.wait)
				if from := st.window.From; from > 0 && from != st.from {
					st.from, st.froms = from, st.shown
				}
				return
			}
			st.ok = st.ok && !req.reread
			a.releaseMedia()
			a.stopFollow("", false)
			st.err = friendly(r.err)
			if api := docRefusal(r.err); api != nil {
				st.err, st.refused, st.conflict = api.Message, true, api.Status == http.StatusConflict
				st.ok = false
				if api.Status == http.StatusNotFound || api.Status == http.StatusForbidden {
					a.forgetDoc(req.path)
				}
			}
			var bad *APIError
			if errors.As(r.err, &bad) && bad.Status == http.StatusBadRequest {
				st.from, st.froms = 1, nil
			}
			return
		}
		if req.reread && !st.follow.on && st.from != req.from {
			a.loadDoc()
			return
		}
		if !req.ok {
			st.seen, st.changed, st.changedSaid = Doc{}, false, false
		}
		st.doc, st.ok, st.wait, st.reread = r.doc, true, retryWait{}, false
		if a.Screen == DocScreen {
			a.rememberDoc(req.path)
		}
		if st.table != nil && r.table != nil {
			st.table.take(r.table)
			r.table = st.table
		}
		st.window, st.body, st.image, st.row, st.table = r.window, r.body, r.image, r.row, r.table
		if from := r.window.From; from > 0 && from != st.from {
			st.from, st.froms = from, nil
		}
		st.open, st.missing = r.open, r.missing
		st.srcLines = nil
		a.settleMedia(r)
		if req.reread {
			st.lineNote, st.lineBad = "", false
			st.follow.note, st.follow.bad = "", false
			a.renewReads()
		}
	}
	if post == nil {
		r := readDoc(ctx, model, fleet, req, env)
		cancel()
		apply(r)
		return
	}
	go func() {
		r := readDoc(ctx, model, fleet, req, env)
		cancel()
		post(func() { apply(r) })
	}()
}

func (a *App) renewReads() {
	st := &a.doc
	f := &st.follow
	a.recountFind()
	if f.on && !(a.docLinesShown() && a.docWindowed()) {
		a.stopFollow("", false)
	}
	st.followed = false
	switch {
	case f.on:
		a.dropJump()
		f.gen++
		f.busy = false
		a.followEnd()
	case st.jump != nil:
		st.jump()
	}
}

func (a *App) docWindowAt(from int, later bool) {
	st := &a.doc
	a.dropJump()
	if st.from == st.window.From {
		st.shown = slices.Clone(st.froms)
	}
	if later {
		st.froms = append(st.froms, st.from)
	} else if n := len(st.froms); n > 0 {
		st.froms = st.froms[:n-1]
	}
	st.from = from
	a.stopFollow("", false)
	a.viewerScroll = ui.ScrollState{}
	a.loadDoc()
}

func (a *App) docEarlier() {
	if n := len(a.doc.froms); n > 0 {
		a.docWindowAt(a.doc.froms[n-1], false)
	}
}

func (a *App) docRel(dest string) (string, bool) {
	if _, board := a.linkTarget(dest); !board {
		return "", false
	}
	args, ok := boardOpenArgs(a.Fleet.ID, dest)
	if !ok || len(args) != 2 || args[0] != "--doc" {
		return "", false
	}
	return args[1], true
}

func (a *App) openDocLink(dest string) bool {
	rel, ok := a.docRel(dest)
	if ok {
		a.OpenDoc(rel)
	}
	return ok
}

func (a *App) docLink(dest string) (string, bool) {
	if rel, ok := a.docRel(dest); ok {
		return rel, true
	}
	u, err := url.Parse(dest)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") ||
		strings.ContainsAny(u.Path, "\\\x00") {
		return "", false
	}
	rel := path.Join(path.Dir(a.Ref), u.Path)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}
