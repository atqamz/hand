package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
	pictures "github.com/atqamz/hand/internal/markdown"
)

func (a *App) plain(c *ui.Context, text string) ui.Element {
	if strings.Contains(text, "\r") {
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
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
		hits = kit.LinkedRuns(c, kit.ColorsFor(c.Theme().Dark), 0, text, links, &spans, func(from, to int) []ui.Span {
			return []ui.Span{{Text: text[from:to]}}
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
