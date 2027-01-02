package desktop

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	longWord    = 24
	longWordCut = 8
	tableIndent = 2
	tableBar    = 10
)

func tableWidths(natural, least []float32, room float32) (widths []float32, total float32) {
	var want, need float32
	for k := range natural {
		want += natural[k]
		need += least[k]
	}
	widths = make([]float32, len(natural))
	for k := range natural {
		switch {
		case want <= room:
			widths[k] = natural[k]
		case need <= room:
			widths[k] = least[k] + float32(math.Floor(float64((room-need)*(natural[k]-least[k])/(want-need))))
		default:
			widths[k] = least[k]
		}
		total += widths[k]
	}
	return widths, total
}

func leastWidth(c *ui.Context, spans []ui.Span) float32 {
	var least float32
	for _, sp := range spans {
		for _, word := range strings.Fields(sp.Text) {
			if utf8.RuneCountInString(word) > longWord {
				word = string([]rune(word)[:longWordCut])
			}
			sp.Text = word
			w, _ := c.MeasureText(0, sp)
			least = max(least, w)
		}
	}
	return least
}

func (a *App) chatTable(c *ui.Context, d *parser.Document, i int) bool {
	b := d.Block(i)
	cols := len(b.Align)
	for r := i + 1; r < b.Next; r = d.Block(r).Next {
		for cell := r + 1; cell < d.Block(r).Next; cell = d.Block(cell).Next {
			for _, n := range d.Inlines(cell) {
				if n.Kind == parser.FootnoteRef {
					return false
				}
			}
		}
	}
	th := a.mdTheme(c)
	padX, padY := th.TableCellPadding[0]*th.FontSize, th.TableCellPadding[1]*th.FontSize
	natural, least := make([]float32, cols), make([]float32, cols)
	for r := i + 1; r < b.Next; r = d.Block(r).Next {
		k := 0
		for cell := r + 1; cell < d.Block(r).Next && k < cols; cell = d.Block(cell).Next {
			md := &mdBuild{th: &th, in: d.Inlines(cell)}
			md.inlines(0, len(md.in), cellStyle(d.Block(r).Header, th.StrongWeight), -1)
			var spans []ui.Span
			for _, p := range md.pieces {
				spans = append(spans, p.spans...)
			}
			w, _ := c.MeasureText(0, spans...)
			edges := 2*padX + 1
			natural[k] = max(natural[k], float32(math.Ceil(float64(w)))+edges)
			least[k] = max(least[k], float32(math.Ceil(float64(leastWidth(c, spans))))+edges)
			k++
		}
	}
	room := a.balloonW - 2
	for p := b.Parent; p > 0; p = d.Block(p).Parent {
		if kind := d.Block(p).Kind; kind == parser.List || kind == parser.Quote {
			room -= tableIndent * th.FontSize
		}
	}
	widths, total := tableWidths(natural, least, room)
	over := total > room+0.5
	var grid ui.Rect
	ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Children(func() {
		scroll := ui.ScrollHorizontal(c).AlignSelf(ui.Stretch)
		if over {
			scroll.Padding(0, 0, tableBar)
		}
		scroll.Children(func() {
			table := ui.Column(c).Border(1, th.TableBorder).Radius(th.FontSize * 0.3).Clip().Shrink(0).Role(ui.RoleTable)
			table.Draw(func(_ *ui.Painter, r ui.Rect) { grid = r })
			table.Children(func() {
				n := 0
				for r := i + 1; r < b.Next; r = d.Block(r).Next {
					header := d.Block(r).Header
					row := ui.Row(c).Role(ui.RoleRow).AlignItems(ui.Stretch)
					if header {
						row.Background(th.TableHeader)
					}
					if n > 0 {
						row.BorderWidth(1, 0, 0, 0).BorderColor(th.TableBorder)
					}
					row.Children(func() {
						k := 0
						for cell := r + 1; cell < d.Block(r).Next && k < cols; cell = d.Block(cell).Next {
							box := ui.Column(c).Width(widths[k]).Padding(padY, padX)
							if header {
								box.Role(ui.RoleColumnHeader)
							} else {
								box.Role(ui.RoleCell)
							}
							if k > 0 {
								box.BorderWidth(0, 0, 0, 1).BorderColor(th.TableBorder)
							}
							align := ui.Start
							switch b.Align[k] {
							case parser.AlignCenter:
								align = ui.Center
							case parser.AlignRight:
								align = ui.End
							}
							box.Children(func() {
								a.inlineText(c, &th, d.Inlines(cell), cellStyle(header, th.StrongWeight)).TextAlign(align)
							})
							k++
						}
					})
					n++
				}
			})
		})
		if over {
			ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(tableBar).IgnoreInput(true).Label("More columns").
				Draw(func(p *ui.Painter, r ui.Rect) {
					p.Scrollbar(ui.Scrollbar{Box: r, Horizontal: true, View: r.W, Content: grid.W, Offset: r.X - grid.X}, ui.ScrollbarState{})
				})
		}
	})
	return true
}

func cellStyle(header bool, strong int) mdStyle {
	if header {
		return mdStyle{weight: strong}
	}
	return mdStyle{}
}
