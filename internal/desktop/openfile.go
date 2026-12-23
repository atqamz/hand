package desktop

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/atqamz/hand/internal/gstreamer"
)

const (
	openPlain = "Open"
	openVideo = "Open in the video player"
	openSound = "Open in the audio player"

	textHeadMax = 64 << 10
	svgMax      = 8 << 20
)

var errNotWhatItsNameSays = errors.New("its content is not what its name says")

type openRule struct {
	label string
	is    func(r io.ReaderAt, size int64) bool
}

var openRules = map[string]openRule{
	".png":  {openPlain, startsWith("\x89PNG\r\n\x1a\n")},
	".jpg":  {openPlain, startsWith("\xff\xd8\xff")},
	".jpeg": {openPlain, startsWith("\xff\xd8\xff")},
	".gif":  {openPlain, startsWith("GIF87a", "GIF89a")},
	".webp": {openPlain, riff("WEBP")},
	".bmp":  {openPlain, startsWith("BM")},
	".svg":  {openPlain, isPlainSVG},

	".mp4":  {openVideo, atom("ftyp")},
	".m4v":  {openVideo, atom("ftyp")},
	".mov":  {openVideo, atom("ftyp", "moov", "mdat", "wide")},
	".webm": {openVideo, startsWith("\x1a\x45\xdf\xa3")},
	".mkv":  {openVideo, startsWith("\x1a\x45\xdf\xa3")},
	".avi":  {openVideo, riff("AVI ")},
	".ogv":  {openVideo, startsWith("OggS")},

	".mp3":  {openSound, isMP3},
	".wav":  {openSound, riff("WAVE")},
	".ogg":  {openSound, startsWith("OggS")},
	".oga":  {openSound, startsWith("OggS")},
	".opus": {openSound, startsWith("OggS")},
	".flac": {openSound, startsWith("fLaC")},
	".m4a":  {openSound, atom("ftyp")},

	".pdf":      {openPlain, startsWith("%PDF-")},
	".docx":     {openPlain, zipHas("word/document.xml")},
	".xlsx":     {openPlain, zipHas("xl/workbook.xml")},
	".pptx":     {openPlain, zipHas("ppt/presentation.xml")},
	".odt":      {openPlain, openDocument("text")},
	".ods":      {openPlain, openDocument("spreadsheet")},
	".odp":      {openPlain, openDocument("presentation")},
	".md":       {openPlain, isPlainText},
	".markdown": {openPlain, isPlainText},
	".txt":      {openPlain, isPlainText},
	".log":      {openPlain, isPlainText},
	".csv":      {openPlain, isPlainText},
	".tsv":      {openPlain, isPlainText},
	".json":     {openPlain, isPlainText},
}

func openLabelOf(name string) string {
	return openRules[strings.ToLower(filepath.Ext(name))].label
}

func openableFile(path string) string {
	rule, ok := openRules[strings.ToLower(filepath.Ext(path))]
	if !ok {
		return ""
	}
	if info, err := os.Stat(path); err != nil || info.Mode()&fs.ModeType != 0 {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !rule.is(f, info.Size()) {
		return ""
	}
	return rule.label
}

func head(r io.ReaderAt, n int) []byte {
	b := make([]byte, n)
	got, _ := r.ReadAt(b, 0)
	return b[:got]
}

func startsWith(magic ...string) func(io.ReaderAt, int64) bool {
	return func(r io.ReaderAt, _ int64) bool {
		return slices.ContainsFunc(magic, func(m string) bool { return string(head(r, len(m))) == m })
	}
}

func riff(form string) func(io.ReaderAt, int64) bool {
	return func(r io.ReaderAt, _ int64) bool {
		b := head(r, 12)
		return len(b) == 12 && string(b[:4]) == "RIFF" && string(b[8:]) == form
	}
}

func atom(kinds ...string) func(io.ReaderAt, int64) bool {
	return func(r io.ReaderAt, _ int64) bool {
		b := head(r, 8)
		return len(b) == 8 && slices.Contains(kinds, string(b[4:]))
	}
}

func isMP3(r io.ReaderAt, _ int64) bool {
	b := head(r, 3)
	return len(b) == 3 && (string(b) == "ID3" || b[0] == 0xff && b[1]&0xe0 == 0xe0 && b[1]&0x06 == 0x02)
}

func zipHas(entry string) func(io.ReaderAt, int64) bool {
	return func(r io.ReaderAt, size int64) bool {
		z, err := zip.NewReader(r, size)
		if err != nil {
			return false
		}
		has := func(name string) bool {
			return slices.ContainsFunc(z.File, func(f *zip.File) bool { return f.Name == name })
		}
		return has("[Content_Types].xml") && has(entry)
	}
}

func openDocument(kind string) func(io.ReaderAt, int64) bool {
	want := "application/vnd.oasis.opendocument." + kind
	return func(r io.ReaderAt, size int64) bool {
		z, err := zip.NewReader(r, size)
		if err != nil || len(z.File) == 0 || z.File[0].Name != "mimetype" {
			return false
		}
		f, err := z.File[0].Open()
		if err != nil {
			return false
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, int64(len(want))+1))
		return err == nil && string(b) == want
	}
}

func isPlainText(r io.ReaderAt, size int64) bool {
	b := head(r, textHeadMax)
	if bytes.IndexByte(b, 0) >= 0 || bytes.HasPrefix(bytes.TrimPrefix(b, []byte("\ufeff")), []byte("#!")) {
		return false
	}
	if int64(len(b)) < size {
		for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
			if last, n := utf8.DecodeLastRune(b); last != utf8.RuneError || n != 1 {
				break
			}
			b = b[:len(b)-1]
		}
	}
	return utf8.Valid(b)
}

func isPlainSVG(r io.ReaderAt, size int64) bool {
	if size > svgMax {
		return false
	}
	d := xml.NewDecoder(io.NewSectionReader(r, 0, size))
	rooted := false
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			return rooted
		}
		if err != nil {
			return false
		}
		switch t := token.(type) {
		case xml.ProcInst:
			if t.Target != "xml" {
				return false
			}
		case xml.Directive:
			if bytes.Contains(t, []byte("ENTITY")) {
				return false
			}
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if !rooted && name != "svg" {
				return false
			}
			rooted = true
			switch name {
			case "script", "iframe", "object", "embed", "handler":
				return false
			}
			for _, a := range t.Attr {
				attr := strings.ToLower(a.Name.Local)
				value := strings.Map(func(r rune) rune {
					if unicode.IsSpace(r) || unicode.IsControl(r) {
						return -1
					}
					return unicode.ToLower(r)
				}, a.Value)
				if strings.HasPrefix(attr, "on") || attr == "srcdoc" || strings.Contains(value, "javascript:") {
					return false
				}
			}
		}
	}
}

func (a *App) localDocFile() string {
	if a.Fleet.Host != "" || a.Fleet.Home == "" {
		return ""
	}
	return a.fullDocPath(a.Ref)
}

func (a *App) openDocFile() {
	if a.OpenFile == nil || a.doc.open == "" || a.doc.saving {
		return
	}
	if path := a.localDocFile(); path != "" {
		a.openChecked(path)
		return
	}
	a.saveDocThen(true)
}

func (a *App) openChecked(path string) {
	open, op := a.OpenFile, a.docOp
	a.doc.note, a.doc.said, a.doc.noteBad = a.savedNote(), a.savedNote(), false
	a.offload(func() func() {
		ok := openableFile(path) != ""
		return func() {
			err := errNotWhatItsNameSays
			if ok {
				err = open(path)
			}
			if err != nil && a.docOp == op {
				a.doc.note, a.doc.noteBad = "Not opened: "+friendly(err), true
			}
		}
	})
}

func (a *App) savedNote() string {
	if a.doc.saved == "" {
		return ""
	}
	return "Saved " + docSize(a.doc.savedSize) + " to " + shownText(a.doc.saved)
}

func (a *App) openButton(c *ui.Context, k kit.Colors) {
	if a.OpenFile == nil || a.doc.open == "" {
		return
	}
	if kit.Button(c, k, "doc:open", a.doc.open, 0, a.doc.saving || a.localDocFile() == "" && a.SaveAs == nil) {
		a.openDocFile()
	}
}

func (a *App) savedButtons(c *ui.Context, k kit.Colors) {
	st := &a.doc
	if st.saved == "" || st.note == "" {
		return
	}
	ui.Row(c).Gap(kit.Space8).Wrap().Label("Saved file").Children(func() {
		if a.OpenFile != nil && st.savedOpen != "" && kit.LabeledButton(c, k, "doc:saved:open", st.savedOpen, strings.Replace(st.savedOpen, openPlain, "Open the saved file", 1), 0, false) {
			a.openChecked(st.saved)
		}
		if a.ShowFile != nil && kit.Button(c, k, "doc:saved:show", "Show in folder", 0, false) {
			a.ShowFile(st.saved)
		}
	})
}

func (a *App) docCarded() bool {
	st := &a.doc
	switch st.doc.Kind {
	case "text", "html", "csv", "tsv":
		return false
	case "pdf", "video":
		return st.row != "" || len(st.missing.Packages) > 0 || a.web.path == a.Ref && a.web.notice != ""
	}
	return st.row != ""
}

func (a *App) docCannotCard(c *ui.Context, k kit.Colors, text string) {
	kit.DocNotice(c, k, text, func() {
		a.openButton(c, k)
		a.docDownload(c, k)
	})
}

func (a *App) docPartsCard(c *ui.Context, k kit.Colors, m gstreamer.Missing) {
	verb := " is not installed."
	list := m.Packages[0]
	if n := len(m.Packages); n > 1 {
		verb = " are not installed."
		list = strings.Join(m.Packages[:n-1], ", ") + " and " + m.Packages[n-1]
	}
	kit.DocCommandNotice(c, k, "This video cannot play: "+list+verb, m.Command, func() {
		if m.Command != "" {
			a.copyCommand(c, k, m.Command)
		}
		a.openButton(c, k)
		if a.doc.open == "" || a.OpenFile == nil {
			a.docDownload(c, k)
		}
	})
}

func (a *App) copyCommand(c *ui.Context, k kit.Colors, command string) {
	label := "Copy command"
	key := "doc:command:" + command
	if a.copiedKey == key && !a.copiedAt.IsZero() && c.Now().Sub(a.copiedAt) < copyReceipt {
		label = "Copied"
	}
	if kit.Button(c, k, "doc:command", label, 0, false) {
		c.WriteClipboard(command)
		c.Announce("Copied")
		a.copiedKey, a.copiedAt = key, c.Now()
		c.After(copyReceipt)
	}
}
