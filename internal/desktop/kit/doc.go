package kit

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const (
	DocBadge  = 48
	docGutter = 22
	docDigits = 8
)

func DocRow(c *ui.Context, k Colors, key, badge, name, meta string, plain bool, menu func(m *ui.Menu)) bool {
	fg, tone := k.FG, k.Neutral
	var el ui.Element
	if plain {
		fg = k.Muted
		el = ui.Row(c)
	} else {
		el = ui.ButtonBase(c.Key(key)).Cursor(ui.CursorPointer)
		if el.Hovered() {
			el.Background(k.Hover)
		}
		if menu != nil {
			el = el.ContextMenu(menu)
		}
	}
	el.MinHeight(Tap).Padding(0, Space4).Gap(Space10).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(k.Line).Label(name)
	el.Children(func() {
		ui.Row(c).Width(DocBadge).Height(Badge).Shrink(0).Radius(RadiusPill).Background(k.NeutralBG).
			Justify(ui.Center).AlignItems(ui.Center).Label("kind " + badge).Children(func() {
			ui.Text(c, badge).FontSize(Meta.Size).Bold().TextColor(tone).SingleLine()
		})
		ui.Text(c, name).FontSize(Body.Size).TextColor(fg).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if meta != "" {
			ui.Text(c, meta).FontSize(Meta.Size).TextColor(k.Muted).SingleLine().Shrink(0).FontFeatures("tnum")
		}
	})
	return !plain && el.Clicked()
}

func DocNotice(c *ui.Context, k Colors, text string, actions func()) {
	DocCommandNotice(c, k, text, "", actions)
}

func DocCommandNotice(c *ui.Context, k Colors, text, command string, actions func()) {
	ui.Column(c).Gap(Space10).Padding(Space10, Space12).Radius(RadiusMD).
		Background(k.WaitBG).Border(1, k.Line).Children(func() {
		ui.Text(c, text).FontSize(Body.Size).FixedLineHeight(Body.Line)
		if command != "" {
			ui.Text(c, command).Font(Mono).FontSize(Meta.Size).FixedLineHeight(Meta.Line)
		}
		if actions != nil {
			ui.Row(c).Gap(Space8).Wrap().Children(actions)
		}
	})
}

type DocMatch struct {
	From, To int
	Now      bool
}

type DocMarks struct {
	Line   int
	Scroll bool
	Seq    int
	Hits   map[int][]DocMatch
	Links  map[int][]TextLink
	Follow func(dest string)
	Menu   func(m *ui.Menu, dest string)
}

type TextLink struct {
	From, To  int
	Dest, Tip string
}

type linkAt struct{ line, from int }

type LinkHit struct {
	Dest, Label string
}

func LinkMenu(hits []LinkHit, menu func(m *ui.Menu, dest string)) func(m *ui.Menu) {
	if len(hits) == 0 || menu == nil {
		return nil
	}
	return func(m *ui.Menu) {
		if len(hits) == 1 {
			menu(m, hits[0].Dest)
		} else {
			for _, h := range hits {
				label := h.Label
				if label == "" {
					label = h.Dest
				}
				dest := h.Dest
				m.Submenu(label, func(sub *ui.Menu) { menu(sub, dest) })
			}
		}
		m.EditItems()
	}
}

func LinkedRuns(c *ui.Context, k Colors, line int, text string, links []TextLink, pending *[]ui.Span, spans func(from, to int) []ui.Span, follow func(dest string)) []LinkHit {
	at := 0
	var hits []LinkHit
	for _, l := range links {
		if l.From < at || l.To > len(text) || l.From >= l.To {
			continue
		}
		if l.From > at {
			*pending = append(*pending, spans(at, l.From)...)
		}
		if len(*pending) > 0 {
			ui.RichText(c, *pending...)
			*pending = nil
		}
		link := ui.Link(c.Key(linkAt{line, l.From}), "", "").TextColor(k.Accent)
		if l.Dest != "" {
			hits = append(hits, LinkHit{Dest: l.Dest, Label: strings.TrimSpace(text[l.From:l.To])})
		}
		if l.Tip != "" {
			link.Tooltip(l.Tip)
		}
		link.Children(func() {
			inner := spans(l.From, l.To)
			for i := range inner {
				if inner[i].Color == k.FG {
					inner[i].Color = k.Accent
				}
			}
			ui.RichText(c, inner...)
		})
		entered := link.Shortcut(0, ui.KeyEnter)
		if link.Clicked() || entered {
			follow(l.Dest)
		}
		at = l.To
	}
	if at < len(text) {
		*pending = append(*pending, spans(at, len(text))...)
	}
	return hits
}

const (
	docScrollContext = 4
	docBand          = 0.18
	docBar           = 3
)

func docSpans(k Colors, text string, ms []DocMatch, tail string) []ui.Span {
	span := func(s string) ui.Span {
		return ui.Span{Text: s, Font: Mono, Size: Meta.Size, Color: k.FG}
	}
	var out []ui.Span
	at := 0
	for _, m := range ms {
		if m.From < at || m.To > len(text) || m.From >= m.To {
			continue
		}
		if m.From > at {
			out = append(out, span(text[at:m.From]))
		}
		hit := span(text[m.From:m.To])
		hit.Background, hit.Radius = k.WaitBG, RadiusSM
		hit.Underline = true
		if m.Now {
			hit.Background, hit.Color, hit.Weight = k.Wait, k.BG, 700
		}
		out = append(out, hit)
		at = m.To
	}
	out = append(out, span(text[at:]+tail))
	return out
}

func docRun(k Colors, text string, ms []DocMatch) func(from, to int) []ui.Span {
	return func(from, to int) []ui.Span {
		var in []DocMatch
		first, _ := slices.BinarySearchFunc(ms, from+1, func(m DocMatch, after int) int { return cmp.Compare(m.To, after) })
		for _, m := range ms[first:] {
			if m.From >= to {
				break
			}
			in = append(in, DocMatch{From: max(m.From, from) - from, To: min(m.To, to) - from, Now: m.Now})
		}
		return docSpans(k, text[from:to], in, "")
	}
}

func DocLinesMarked(c *ui.Context, k Colors, first int, lines []string, wrap bool, marks DocMarks) {
	last := first + len(lines) - 1
	width := max(len(strconv.Itoa(last)), 3)
	numbers := make([]string, len(lines))
	for i := range lines {
		numbers[i] = strings.Repeat(" ", width-len(strconv.Itoa(first+i))) + strconv.Itoa(first+i)
	}
	gw, _ := c.MeasureText(1e6, ui.Span{Text: strings.Repeat("0", docDigits), Font: Mono, Size: Meta.Size})
	at := marks.Line - first
	marked := marks.Line > 0 && at >= 0 && at < len(lines)
	if wrap {
		ui.Column(c).Padding(Space6, 0).Radius(RadiusMD).Background(k.Card).Border(1, k.Line).Clip().
			Label("Text, wrapped").Children(func() {
			for i, line := range lines {
				row := ui.Row(c.Key(first + i))
				if marked && i == at {
					row.Background(k.AccentBG).Label("Line " + strconv.Itoa(marks.Line))
				}
				row.Children(func() {
					ui.Text(c, numbers[i]).Font(Mono).FontSize(Meta.Size).
						FixedLineHeight(Meta.Line).TextColor(k.Muted).NoWrap().Unselectable().
						Width(gw+docGutter).Padding(0, Space10, 0, Space12).Shrink(0).TextAlign(ui.End)
					if links := marks.Links[i]; len(links) > 0 {
						para := ui.RichText(c).Font(Mono).FontSize(Meta.Size).FixedLineHeight(Meta.Line).Grow(1).MinWidth(0).Padding(0, Space12, 0, 0)
						var hits []LinkHit
						para.Children(func() {
							var spans []ui.Span
							hits = LinkedRuns(c, k, first+i, line, links, &spans, docRun(k, line, marks.Hits[i]), marks.Follow)
							if len(spans) > 0 {
								ui.RichText(c, spans...)
							}
						})
						if menu := LinkMenu(hits, marks.Menu); menu != nil {
							para = para.ContextMenu(menu)
						}
						return
					}
					if ms := marks.Hits[i]; len(ms) > 0 {
						ui.RichText(c, docSpans(k, line, ms, "")...).Font(Mono).FontSize(Meta.Size).FixedLineHeight(Meta.Line).Grow(1).MinWidth(0).Padding(0, Space12, 0, 0)
						return
					}
					ui.Text(c, line).Font(Mono).FontSize(Meta.Size).
						FixedLineHeight(Meta.Line).Grow(1).MinWidth(0).Padding(0, Space12, 0, 0)
				})
				if marked && i == at && marks.Scroll {
					row.ScrollIntoView()
				}
			}
		})
		return
	}
	ui.Row(c).Padding(Space6, 0).Radius(RadiusMD).Background(k.Card).Border(1, k.Line).Clip().
		Label("Text").Children(func() {
		if marked {
			top := Space6 + float32(at)*Meta.Line
			ui.Box(c).Absolute().Top(top).Left(0).Right(0).Height(Meta.Line).Background(k.AccentBG.Alpha(docBand)).Label("Line " + strconv.Itoa(marks.Line))
			ui.Box(c).Absolute().Top(top).Left(0).Width(docBar).Height(Meta.Line).Background(k.Accent)
			if marks.Scroll {
				ui.Box(c.Key("doc:scroll:" + strconv.Itoa(marks.Seq))).Absolute().Top(max(0, top-docScrollContext*Meta.Line)).Left(0).Width(1).
					Height((2*docScrollContext + 1) * Meta.Line).ScrollIntoView()
			}
		}
		ui.Text(c, strings.Join(numbers, "\n")).Font(Mono).FontSize(Meta.Size).
			FixedLineHeight(Meta.Line).TextColor(k.Muted).NoWrap().Unselectable().
			Width(gw+docGutter).Padding(0, Space10, 0, Space12).Shrink(0).TextAlign(ui.End)
		ui.ScrollHorizontal(c).Grow(1).MinWidth(0).Children(func() {
			if len(marks.Links) > 0 {
				para := ui.RichText(c).Font(Mono).FontSize(Meta.Size).FixedLineHeight(Meta.Line).NoWrap().Padding(0, Space12, 0, 0)
				var hits []LinkHit
				para.Children(func() {
					var spans []ui.Span
					for i, line := range lines {
						hits = append(hits, LinkedRuns(c, k, first+i, line, marks.Links[i], &spans, docRun(k, line, marks.Hits[i]), marks.Follow)...)
						if i < len(lines)-1 {
							spans = append(spans, ui.Span{Text: "\n", Font: Mono, Size: Meta.Size, Color: k.FG})
						}
					}
					if len(spans) > 0 {
						ui.RichText(c, spans...)
					}
				})
				if menu := LinkMenu(hits, marks.Menu); menu != nil {
					para = para.ContextMenu(menu)
				}
				return
			}
			if len(marks.Hits) > 0 {
				var spans []ui.Span
				for i, line := range lines {
					tail := "\n"
					if i == len(lines)-1 {
						tail = ""
					}
					spans = append(spans, docSpans(k, line, marks.Hits[i], tail)...)
				}
				ui.RichText(c, spans...).Font(Mono).FontSize(Meta.Size).FixedLineHeight(Meta.Line).NoWrap().Padding(0, Space12, 0, 0)
				return
			}
			ui.Text(c, strings.Join(lines, "\n")).Font(Mono).FontSize(Meta.Size).
				FixedLineHeight(Meta.Line).NoWrap().Padding(0, Space12, 0, 0)
		})
	})
}

func DocPicture(c *ui.Context, k Colors, img ui.ImageSource, w, h float32, name string) {
	iw, ih := ui.ImageSize(img)
	if iw <= 0 || ih <= 0 {
		return
	}
	scale := min(1, (w-2)/iw, (h-2)/ih)
	ui.Box(c).AlignSelf(ui.Start).Radius(RadiusMD).Border(1, k.Line).Background(k.Card).Clip().
		Label(name).Children(func() {
		ui.Image(c, img).Size(iw*scale, ih*scale)
	})
}

func DocStep(c *ui.Context, k Colors, name string, next bool) bool {
	word, kind := "← Previous", "Previous"
	if next {
		word, kind = "Next →", "Next"
	}
	el := ui.ButtonBase(c.Key("doc:" + kind)).MinHeight(Control).Gap(Space8).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(kind + " " + name)
	el.Children(func() {
		ui.Text(c, word).FontSize(Body.Size).TextColor(k.Accent).SingleLine().Shrink(0)
		ui.Text(c, name).FontSize(Meta.Size).TextColor(k.Muted).SingleLine().Ellipsis("…").MinWidth(0)
	})
	return el.Clicked()
}

func DocTheme(c *ui.Context) *markdown.Theme {
	th := &markdown.Theme{FontSize: Message.Size, LineHeight: Message.Line / Message.Size}
	for i := range th.Headings {
		size, top := float32(1), float32(Space16)
		if i < 2 {
			size, top = Heading.Size/Message.Size, Space24
		}
		th.Headings[i] = markdown.HeadingStyle{Size: size, Weight: 600, Color: c.Theme().Text,
			Top: top / Message.Size, Bottom: Space4 / Message.Size}
	}
	return th
}

func DocToggle(c *ui.Context, k Colors, key, label string, on bool) bool {
	state := label + ", off"
	if on {
		state = label + ", on"
	}
	el := ui.ButtonBase(c.Key(key)).Height(Control).Padding(0, Space10).Radius(RadiusMD).
		Border(1, k.LineStrong).Background(k.BG).Justify(ui.Center).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(state)
	if on {
		el.Background(k.AccentBG).Border(2, k.Accent)
	}
	el.Children(func() {
		t := ui.Text(c, label).FontSize(Body.Size).TextColor(k.FG).SingleLine()
		if on {
			t.Bold().TextColor(k.Accent)
		}
	})
	return el.Clicked()
}
