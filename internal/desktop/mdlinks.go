package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/atqamz/hand/internal/desktop/kit"
)

type mdStyle struct {
	weight          int
	italic, strike  bool
	underline       bool
	code, sub, mark bool
	color           ui.Color
	size            float32
	font            string
	inLink          bool
}

type mdPiece struct {
	link  int
	spans []ui.Span
}

type mdBuild struct {
	th     *markdown.Theme
	in     []parser.Inline
	pieces []mdPiece
	html   []string
	onLink func(string)
}

func (a *App) withLinkBlock(prev func(*ui.Context, *parser.Document, int) bool) func(*ui.Context, *parser.Document, int) bool {
	return func(c *ui.Context, d *parser.Document, i int) bool {
		if prev != nil && prev(c, d, i) {
			return true
		}
		if a.balloonW > 0 && d.Block(i).Kind == parser.Table {
			return a.chatTable(c, d, i)
		}
		return a.linkBlock(c, d, i)
	}
}

func (a *App) mdTheme(c *ui.Context) markdown.Theme {
	def := *markdown.DefaultTheme(c.Theme())
	t := a.md.Theme
	if t == nil {
		return def
	}
	out := *t
	f := func(v *float32, d float32) {
		if *v == 0 {
			*v = d
		}
	}
	s := func(v *string, d string) {
		if *v == "" {
			*v = d
		}
	}
	co := func(v *ui.Color, d ui.Color) {
		if *v == (ui.Color{}) {
			*v = d
		}
	}
	f(&out.FontSize, def.FontSize)
	s(&out.Font, def.Font)
	s(&out.CodeFont, def.CodeFont)
	f(&out.LineHeight, def.LineHeight)
	f(&out.CodeLineHeight, def.CodeLineHeight)
	co(&out.Text, def.Text)
	co(&out.Muted, def.Muted)
	co(&out.Link, def.Link)
	co(&out.Strong, out.Text)
	if out.StrongWeight == 0 {
		out.StrongWeight = def.StrongWeight
	}
	co(&out.Code, out.Text)
	co(&out.CodeBackground, def.CodeBackground)
	f(&out.CodeSize, def.CodeSize)
	f(&out.BlockSpacing, def.BlockSpacing)
	f(&out.ItemSpacing, def.ItemSpacing)
	for i := range out.Headings {
		h, d := &out.Headings[i], def.Headings[i]
		f(&h.Size, d.Size)
		if h.Weight == 0 {
			h.Weight = d.Weight
		}
		if i == 5 {
			co(&h.Color, out.Muted)
		} else {
			co(&h.Color, out.Text)
		}
		f(&h.Top, d.Top)
		f(&h.Bottom, d.Bottom)
	}
	f(&out.ListIndent, def.ListIndent)
	co(&out.QuoteBar, def.QuoteBar)
	co(&out.QuoteText, out.Muted)
	f(&out.QuoteBarWidth, def.QuoteBarWidth)
	co(&out.Rule, def.Rule)
	co(&out.CodeBlockBackground, def.CodeBlockBackground)
	co(&out.CodeBlockBorder, def.CodeBlockBorder)
	f(&out.CodeBlockRadius, def.CodeBlockRadius)
	f(&out.CodeBlockPadding, def.CodeBlockPadding)
	if out.CodeColors == nil {
		out.CodeColors = def.CodeColors
	}
	co(&out.TableBorder, def.TableBorder)
	co(&out.TableHeader, def.TableHeader)
	f(&out.TableCellPadding[0], def.TableCellPadding[0])
	f(&out.TableCellPadding[1], def.TableCellPadding[1])
	f(&out.TableMaxColumn, def.TableMaxColumn)
	co(&out.Mark, def.Mark)
	co(&out.Checkbox, def.Checkbox)
	return out
}

func (a *App) linkBlock(c *ui.Context, d *parser.Document, i int) bool {
	b := d.Block(i)
	switch b.Kind {
	case parser.ThematicBreak:
		th := a.mdTheme(c)
		ui.Box(c).Height(1).Background(th.Rule).AlignSelf(ui.Stretch).Margin(th.FontSize*0.25, 0)
		return true
	case parser.Paragraph, parser.Heading:
	default:
		return false
	}
	in := d.Inlines(i)
	hasLink := false
	for _, n := range in {
		switch n.Kind {
		case parser.Link:
			hasLink = true
		case parser.FootnoteRef:
			return false
		}
	}
	if !hasLink {
		return false
	}
	th := a.mdTheme(c)
	base := mdStyle{}
	for p := b.Parent; p > 0; p = d.Block(p).Parent {
		switch d.Block(p).Kind {
		case parser.Quote:
			base.color = th.QuoteText
		case parser.FootnoteDefinition:
			base.color = th.Muted
			base.size = th.FontSize * 0.875
		}
	}
	var heading markdown.HeadingStyle
	if b.Kind == parser.Heading {
		lvl := min(max(b.Level, 1), 6)
		heading = th.Headings[lvl-1]
		base.weight = heading.Weight
		base.size = heading.Size * th.FontSize
		base.color = heading.Color
	}
	el := a.inlineText(c, &th, in, base)
	if b.Kind == parser.Heading {
		el.Role(ui.RoleHeading).Level(b.Level)
		if heading.Rule {
			el.BorderWidth(0, 0, 1, 0).BorderColor(th.Rule).Padding(0, 0, th.FontSize*0.3, 0)
		}
	}
	return true
}

func (a *App) inlineText(c *ui.Context, th *markdown.Theme, in []parser.Inline, base mdStyle) ui.Element {
	md := &mdBuild{th: th, in: in, onLink: a.md.OnLink}
	md.inlines(0, len(in), base, -1)
	pieces := md.pieces
	offsets := make([]int, len(pieces))
	at := 0
	for i := range pieces {
		offsets[i] = at
		for _, sp := range pieces[i].spans {
			at += len(sp.Text)
		}
	}
	var el ui.Element
	switch {
	case len(pieces) == 0:
		el = ui.Text(c, "")
	case pieces[0].link == -1:
		el = ui.RichText(c, pieces[0].spans...)
		pieces = pieces[1:]
		offsets = offsets[1:]
	default:
		el = ui.RichText(c)
	}
	var hits []kit.LinkHit
	if len(pieces) > 0 {
		el.Children(func() {
			for i, p := range pieces {
				if p.link < 0 {
					ui.RichText(c, p.spans...)
					continue
				}
				in := md.in[p.link]
				l := ui.Link(c.Key(offsets[i]), "", "")
				clicked := l.Clicked()
				l.TextColor(th.Link)
				l.Children(func() {
					ui.RichText(c, p.spans...)
				})
				if in.Title != "" {
					l.Tooltip(in.Title)
				} else if !in.Auto && !in.Pending && in.Dest != "" && !strings.HasPrefix(in.Dest, "#") {
					l.Tooltip(in.Dest)
				}
				if !in.Pending && in.Dest != "" {
					var label strings.Builder
					for _, sp := range p.spans {
						label.WriteString(sp.Text)
					}
					hits = append(hits, kit.LinkHit{Dest: in.Dest, Label: strings.TrimSpace(label.String())})
				}
				if clicked && md.onLink != nil {
					md.onLink(in.Dest)
				}
			}
		})
	}
	if menu := kit.LinkMenu(hits, func(m *ui.Menu, dest string) { a.linkMenu(c, dest)(m) }); menu != nil {
		el = el.ContextMenu(menu)
	}
	return el
}

func (b *mdBuild) piece(link int) *mdPiece {
	if len(b.pieces) == 0 || b.pieces[len(b.pieces)-1].link != link {
		b.pieces = append(b.pieces, mdPiece{link: link})
	}
	return &b.pieces[len(b.pieces)-1]
}

func (b *mdBuild) addSpan(text string, s mdStyle, link int) {
	if text == "" {
		return
	}
	th := b.th
	sp := ui.Span{Text: text, Font: th.Font, Size: th.FontSize, Weight: s.weight, Italic: s.italic, Strikethrough: s.strike, Underline: s.underline}
	if s.size != 0 {
		sp.Size = s.size
	}
	if s.font != "" {
		sp.Font = s.font
	}
	if s.code {
		sp.Font = th.CodeFont
		sp.Size = th.FontSize * th.CodeSize
		if s.size != 0 {
			sp.Size = s.size * th.CodeSize
		}
		sp.Background = th.CodeBackground
		sp.Radius = max(3, sp.Size/4)
		if !s.inLink {
			sp.Color = th.Code
		}
	}
	if s.inLink && th.LinkWeight > s.weight {
		sp.Weight = th.LinkWeight
	}
	if s.sub {
		sp.Size *= 0.75
	}
	if s.mark {
		sp.Background = th.Mark
	}
	if s.color.A > 0 {
		sp.Color = s.color
	}
	p := b.piece(link)
	p.spans = append(p.spans, sp)
}

func (b *mdBuild) inlines(from, to int, s mdStyle, link int) {
	in := b.in
	for k := from; k < to; k = in[k].Next {
		n := &in[k]
		switch n.Kind {
		case parser.Text:
			b.addSpan(n.Text, b.htmlStyle(s), link)
		case parser.SoftBreak:
			b.addSpan(" ", s, link)
		case parser.LineBreak:
			b.addSpan("\n", s, link)
		case parser.Code:
			cs := b.htmlStyle(s)
			cs.code = true
			b.addSpan(n.Text, cs, link)
		case parser.Emphasis:
			cs := s
			cs.italic = true
			b.inlines(k+1, n.Next, cs, link)
		case parser.Strong:
			cs := s
			cs.weight = b.th.StrongWeight
			if cs.color.A == 0 && !cs.inLink && b.th.Strong != b.th.Text {
				cs.color = b.th.Strong
			}
			b.inlines(k+1, n.Next, cs, link)
		case parser.Strikethrough:
			cs := s
			cs.strike = true
			b.inlines(k+1, n.Next, cs, link)
		case parser.Link:
			if s.inLink {
				b.inlines(k+1, n.Next, s, link)
				continue
			}
			cs := s
			cs.inLink = true
			cs.color = ui.Color{}
			b.inlines(k+1, n.Next, cs, k)
		case parser.Image:
			cs := s
			cs.color = b.th.Muted
			alt := parser.PlainText(in[k+1 : n.Next])
			if alt == "" {
				alt = "image"
			}
			b.addSpan("["+alt+"]", cs, link)
		case parser.HTML:
			if !b.inlineHTML(n.Text, s, link) {
				b.addSpan(n.Text, s, link)
			}
		case parser.Math:
			cs := s
			cs.font = b.th.CodeFont
			cs.color = b.th.Muted
			if !cs.italic {
				cs.size = b.th.CodeSize * b.th.FontSize
			}
			b.addSpan(n.Text, cs, link)
		}
	}
}

func (b *mdBuild) inlineHTML(tag string, s mdStyle, link int) bool {
	t := strings.ToLower(strings.Trim(tag, "<>/ \t\n"))
	if i := strings.IndexAny(t, " \t\n"); i >= 0 {
		t = t[:i]
	}
	closing := strings.HasPrefix(tag, "</")
	switch t {
	case "br":
		b.addSpan("\n", s, link)
		return true
	case "b", "strong", "i", "em", "u", "ins", "s", "del", "strike", "code", "kbd", "samp", "mark", "sub", "sup", "small":
	default:
		return false
	}
	if closing {
		for i := len(b.html) - 1; i >= 0; i-- {
			if b.html[i] == t {
				b.html = append(b.html[:i], b.html[i+1:]...)
				break
			}
		}
	} else if !strings.HasSuffix(tag, "/>") {
		b.html = append(b.html, t)
	}
	return true
}

func (b *mdBuild) htmlStyle(s mdStyle) mdStyle {
	for _, t := range b.html {
		switch t {
		case "b", "strong":
			s.weight = b.th.StrongWeight
		case "i", "em":
			s.italic = true
		case "u", "ins":
			s.underline = true
		case "s", "del", "strike":
			s.strike = true
		case "code", "kbd", "samp":
			s.code = true
		case "mark":
			s.mark = true
		case "sub", "sup", "small":
			s.sub = true
		}
	}
	return s
}
