package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
	pictures "github.com/atqamz/hand/internal/markdown"
)

var newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func (a *App) plain(c *ui.Context, text string) ui.Element {
	return a.linkedText(c, kit.ColorsFor(c.Theme().Dark), text, false)
}

func (a *App) plainCaption(c *ui.Context, k kit.Colors, text string) ui.Element {
	k.Accent = k.CaptionFG
	return a.linkedText(c, k, text, true)
}

func (a *App) linkedText(c *ui.Context, k kit.Colors, text string, underline bool) ui.Element {
	if strings.Contains(text, "\r") {
		text = newlines.Replace(text)
	}
	text = shownText(text)
	links := a.literal(text)
	if len(links) == 0 {
		return ui.Text(c, text)
	}
	para := ui.RichText(c)
	var hits []kit.LinkHit
	para.Children(func() {
		var spans []ui.Span
		hits = kit.LinkedRuns(c, k, 0, text, links, &spans, func(from, to int) []ui.Span {
			isLink := slices.ContainsFunc(links, func(l kit.TextLink) bool { return l.From == from })
			return []ui.Span{{Text: text[from:to], Underline: underline && isLink}}
		}, func(dest string) { a.follow(c, dest) })
		if len(spans) > 0 {
			ui.RichText(c, spans...)
		}
	})
	if menu := kit.LinkMenu(hits, func(m *ui.Menu, dest string) { a.linkMenu(c, dest)(m) }); menu != nil {
		para = para.ContextMenu(menu)
	}
	return para
}

func (a *App) optionNote(c *ui.Context, o Option) func() {
	if o.Note == "" {
		return nil
	}
	return func() {
		k := kit.ColorsFor(c.Theme().Dark)
		a.plain(c, shownText(o.Note)).FontSize(kit.Body.Size).TextColor(k.Muted)
	}
}

func (a *App) written(c *ui.Context, text string, style func(ui.Element)) {
	for _, s := range pictures.Typed(text) {
		if s.Pictures != nil {
			a.pictureRow(c, s.Pictures)
		} else {
			style(a.plain(c, s.Text))
		}
	}
}
