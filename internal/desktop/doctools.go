package desktop

import (
	"context"
	"io"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/atqamz/hand/internal/fsx"
)

func (a *App) docCopyable() bool {
	switch a.doc.doc.Kind {
	case "text", "csv", "tsv", "html":
		return true
	case "markdown":
		return a.doc.row == ""
	}
	return false
}

func (a *App) docTextual() bool {
	d, st := a.doc.doc, &a.doc
	return d.Kind == "text" || d.Kind == "markdown" && st.row == "" || d.Kind == "html" && a.htmlAsSource()
}

func (a *App) docIsTable() bool {
	d := a.doc.doc
	return (d.Kind == "csv" || d.Kind == "tsv") && a.doc.table != nil
}

func (a *App) docWindowed() bool {
	d := a.doc.doc
	return d.Kind == "text" || d.Kind == "html"
}

func (a *App) docSourceable() bool {
	d := a.doc.doc
	return d.Kind == "markdown" && a.doc.row == "" || d.Kind == "html"
}

func (a *App) docLinesShown() bool {
	d := a.doc.doc
	return d.Kind == "text" || d.Kind == "markdown" && a.sourceShown() && a.doc.row == "" || d.Kind == "html" && a.htmlAsSource()
}

func (a *App) docActions(c *ui.Context, k kit.Colors, p palette, d Doc) {
	if d.Kind == "folder" {
		return
	}
	a.flushClip(c)
	ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Wrap().Shrink(0).Label("Document actions").Children(func() {
		sourceable := a.docSourceable()
		if sourceable {
			a.docSwitch(c, k)
		}
		if (sourceable || a.docLinesShown()) && kit.Button(c, k, "doc:tool:find", "Find", 0, false) {
			a.findInDoc()
		}
		if !a.docCarded() {
			a.openButton(c, k)
		}
		a.docOverflow(c, k, d)
	})
}

func (a *App) docNote(c *ui.Context, k kit.Colors, p palette) {
	if a.doc.note == "" {
		return
	}
	if a.doc.note != a.doc.said {
		a.doc.said = a.doc.note
		c.Announce(a.doc.note)
	}
	tone := p.neutral
	if a.doc.noteBad {
		tone = p.fail
	}
	ui.Text(c, shownText(a.doc.note)).FontSize(kit.Meta.Size).TextColor(tone)
	a.savedButtons(c, k)
}

func (a *App) docSwitch(c *ui.Context, k kit.Colors) {
	source := a.sourceShown() || a.doc.doc.Kind == "html" && a.htmlNotice() != ""
	ui.Row(c).Gap(0).AlignItems(ui.Center).Label("Rendered or Source").Children(func() {
		if kit.DocToggle(c, k, "doc:tool:rendered", "Rendered", !source) && (a.sourceShown() || a.htmlAsSource()) {
			a.setDocView(func() { a.DocSource, a.doc.findSource = false, false })
		}
		if kit.DocToggle(c, k, "doc:tool:source", "Source", source) && !a.DocSource {
			a.setDocView(func() { a.DocSource = true })
		}
	}).Tooltip("Rendered or Source. " + docStepTip())
}

func (a *App) sourceShown() bool { return a.DocSource || a.doc.findSource }

func (a *App) findInDoc() {
	if !a.docLinesShown() {
		if !a.docSourceable() {
			return
		}
		a.setDocView(func() { a.doc.findSource = true })
	}
	a.focusFindBox()
}

func (a *App) docOverflow(c *ui.Context, k kit.Colors, d Doc) {
	more := ui.ButtonBase(c.Key("doc:tool:more")).Size(kit.Control, kit.Control).Radius(kit.RadiusMD).
		Border(1, k.LineStrong).Background(k.BG).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Label("More document actions").Tooltip("More document actions. " + docStepTip())
	more.Children(func() { ui.Icon(c, kit.Icon("more")).TextColor(k.Muted) })
	more.PopoverMenuButton(func(m *ui.Menu) {
		label := "Copy contents"
		if d.Kind == "text" && d.Size > docRawMax {
			label = "Copy window"
		}
		key := "doc:contents:" + a.Ref
		if a.copiedKey == key && !a.copiedAt.IsZero() && c.Now().Sub(a.copiedAt) < copyReceipt {
			label = "Copied"
		}
		if a.docCopyable() && m.Item(label).Disabled(a.doc.copying).Chosen() {
			a.copyDoc(c)
		}
		if m.Item("Download").Disabled(a.doc.saving || a.SaveAs == nil).Chosen() {
			a.downloadDoc()
		}
		if a.docTextual() && m.Item("Wide").Checked(a.DocWide).Chosen() {
			a.setDocView(func() { a.DocWide = !a.DocWide })
		}
		if a.docLinesShown() && m.Item("Wrap").Checked(a.DocWrap).Chosen() {
			a.setDocView(func() { a.DocWrap = !a.DocWrap })
		}
	})
}

func (a *App) stepDoc(next bool) {
	d := a.doc.doc
	to := d.Prev
	if next {
		to = d.Next
	}
	if to != nil {
		a.showDoc(to.Path, 1, false)
		a.viewerFocus = true
	}
}

func (a *App) setDocView(set func()) {
	set()
	a.doc.note = ""
	a.viewerScroll = ui.ScrollState{}
	a.viewerFocus = true
	a.settlePrefs()
	if a.doc.doc.Kind == "html" && a.doc.ok {
		a.htmlViewChanged()
	}
}

func (a *App) htmlViewChanged() {
	if a.sourceShown() {
		a.releaseMedia()
		return
	}
	a.loadDoc()
}

func (a *App) flushClip(c *ui.Context) {
	st := &a.doc
	if !st.clipReady {
		return
	}
	text := st.clip
	st.clip, st.clipReady = "", false
	c.WriteClipboard(text)
	c.Announce("Copied")
	a.copiedKey, a.copiedAt = "doc:contents:"+a.Ref, c.Now()
	st.note, st.noteBad = "", false
	c.After(copyReceipt)
}

func (a *App) copyDoc(c *ui.Context) {
	st, d := &a.doc, a.doc.doc
	st.note, st.said, st.noteBad, st.saved = "", "", false, ""
	switch {
	case d.Kind == "markdown" && st.row == "":
		st.clip, st.clipReady = st.body, true
	case d.Kind == "text" && d.Size > docRawMax:
		st.clip, st.clipReady = strings.Join(st.window.Lines, "\n"), true
	case a.docCopyable():
		a.fetchCopy()
	}
	a.flushClip(c)
}

func (a *App) fetchCopy() {
	st, model, fleet, rel := &a.doc, a.Model, a.Fleet.ID, a.Ref
	if model == nil {
		return
	}
	st.copying = true
	op := a.docOp
	a.offload(func() func() {
		ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
		defer cancel()
		b, err := model.DocBytes(ctx, fleet, rel)
		return func() {
			if a.docOp != op || a.Screen != DocScreen || a.Ref != rel || a.Fleet.ID != fleet {
				return
			}
			st := &a.doc
			st.copying = false
			if err != nil {
				st.note, st.noteBad = "Nothing was copied: "+friendly(err), true
				return
			}
			st.clip, st.clipReady = string(b), true
		}
	})
}

func (a *App) downloadDoc() { a.saveDocThen(false) }

func (a *App) saveDocThen(open bool) {
	st, d := &a.doc, a.doc.doc
	if a.SaveAs == nil || st.saving || a.Model == nil {
		return
	}
	st.saving, st.note, st.said, st.noteBad, st.saved = true, "", "", false, ""
	op := a.docOp
	model, fleet, rel, name, save := a.Model, a.Fleet.ID, a.Ref, d.Name, a.SaveAs
	a.offload(func() func() {
		dest := save(name)
		var n int64
		var err error
		var label string
		if dest != "" {
			if n, err = saveDoc(a.Context, model, fleet, rel, dest); err == nil {
				label = openableFile(dest)
			}
		}
		return func() {
			if a.docOp != op || a.Screen != DocScreen || a.Ref != rel || a.Fleet.ID != fleet {
				return
			}
			st := &a.doc
			st.saving = false
			switch {
			case dest == "":
			case err != nil:
				st.note, st.noteBad = "Not saved: "+friendly(err), true
			default:
				st.saved, st.savedSize = dest, n
				st.note = a.savedNote()
				if open && label != "" {
					a.openChecked(dest)
				} else if open {
					st.note, st.noteBad = st.note+". Not opened: "+errNotWhatItsNameSays.Error(), true
				}
			}
		}
	})
}

func saveDoc(ctx context.Context, m ReadModel, fleet, rel, dest string) (int64, error) {
	var n int64
	err := fsx.WriteFile(dest, 0o644, func(w io.Writer) (err error) {
		n, err = m.DocStream(ctx, fleet, rel, w)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func docStepTip() string {
	return keyPrevDoc.label(false) + " and " + keyNextDoc.label(false) + " open the previous and next document in this folder."
}
