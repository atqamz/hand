package kit

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	ListRow  = 56
	ListEdge = 20
	RowSign  = 28
	rowMark  = 30
	rowSide  = 96
	SpikeFor = 180 * time.Millisecond
)

type RowSpec struct {
	Key    string
	Sign   *ui.SVG
	Ink    ui.Color
	Title  string
	Strong bool
	Note   string
	Word   string
	Line   string
	Time   string
	Open   *RowOpen
	Focus  bool
	Inert  bool
	Grab   bool
	Reveal bool
	Parted bool
	Label  string
	Menu   func(m *ui.Menu)
	Side   func()
	At     *ui.Handle
}

type RowOpen struct {
	Shape      ItemShape
	Fill, Line ui.Color
	Ink        ui.Color
	Dashed     bool
	Tail       bool
}

func rowBody(c *ui.Context, k Colors, s RowSpec) {
	quiet := k.Muted
	if s.Open != nil {
		quiet = s.Open.Ink
	}
	if s.Sign != nil {
		ui.Icon(c, s.Sign).Size(RowSign, RowSign).TextColor(s.Ink).Shrink(0)
	}
	ui.Column(c).Grow(1).MinWidth(0).Gap(Space2).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(Space8).Children(func() {
			title := ui.Text(c, s.Title).FontSize(Body.Size).FixedLineHeight(Body.Line).MaxLines(2).Ellipsis("…").Grow(1).MinWidth(0)
			if s.Strong {
				title.Bold()
			}
			if s.Time != "" {
				ui.Text(c, s.Time).FontSize(Meta.Size).FixedLineHeight(Body.Line).TextColor(quiet).FontFeatures("tnum").SingleLine().Ellipsis("…").MaxWidth(rowSide).Shrink(0)
			}
		})
		if s.Note != "" {
			ui.Text(c, s.Note).FontSize(Meta.Size).TextColor(quiet).SingleLine().Ellipsis("…")
		}
		line := s.Line
		if s.Word != "" {
			line = " " + line
		}
		ui.RichText(c, ui.Span{Text: s.Word, Weight: 600, Color: k.FG}, ui.Span{Text: line}).
			FontSize(Meta.Size).TextColor(quiet).FontFeatures("tnum").SingleLine().Ellipsis("…")
	})
}

func ListItem(c *ui.Context, k Colors, s RowSpec) bool {
	clicked := false
	ui.Column(c.Key("item:" + s.Key)).Shrink(0).AlignItems(ui.Stretch).Children(func() {
		row := ui.Row(c).AlignItems(ui.Stretch)
		if s.At != nil {
			row.Bind(s.At)
		}
		switch {
		case s.Open != nil:
			ItemRow(row, s.Open.Shape, s.Open.Fill, s.Open.Line, s.Open.Dashed, s.Open.Tail)
		case s.Focus:
			row.DrawOver(func(p *ui.Painter, b ui.Rect) { p.Stroke(b, k.Accent, RadiusMD, 2) })
		}
		if s.Reveal {
			row.ScrollIntoView()
		}
		row.Children(func() {
			el := ui.ButtonBase(c.Key(s.Key)).Grow(1).MinWidth(0).MinHeight(ListRow).Padding(Space8, 0, Space8, Space12).Gap(Space10).
				AlignItems(ui.Center).Justify(ui.Start).Radius(RadiusMD).Label(s.Label)
			if s.Side == nil {
				el.Padding(Space8, Space12)
			}
			if !s.Inert {
				el.Cursor(ui.CursorPointer)
			}
			if s.Menu != nil {
				el = el.ContextMenu(s.Menu)
			}
			if s.Grab {
				el.Focus()
			}
			el.Children(func() { rowBody(c, k, s) })
			clicked = el.Clicked() && !s.Inert
			if s.Side != nil {
				s.Side()
			}
		})
		inset := float32(Space12)
		if s.Sign != nil {
			inset += RowSign + Space10
		}
		line := ui.Box(c).Height(1).Margin(0, Space12, 0, inset)
		if s.Parted {
			line.Background(k.RowLine)
		}
	})
	return clicked
}

func RowMark(c *ui.Context, k Colors, key, label string, off, open bool) ui.Element {
	ground := k.Button
	if open {
		ground = k.BG
	}
	b := ui.ButtonBase(c.Key(key)).Width(Tap).MinHeight(Tap).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).
		Radius(RadiusMD).Disabled(off).Cursor(ui.CursorPointer).Label(label).Tooltip(label)
	if off {
		b.Opacity(.55)
	}
	b.Children(func() {
		ui.Row(c).Size(rowMark, rowMark).Radius(answerCorner).Background(ground).Justify(ui.Center).AlignItems(ui.Center).
			Children(func() { ui.Icon(c, Icon("check")).TextColor(k.FG) })
	})
	return b
}

func ListGhost(c *ui.Context, k Colors, s RowSpec, leaving bool, full *float32) (done bool) {
	holder := ui.Column(c.Key("item:" + s.Key)).Shrink(0).Clip().AlignItems(ui.Stretch)
	if *full == 0 {
		*full = holder.Bounds().H
	}
	target := float32(0)
	if leaving {
		target = 1
	}
	t := holder.AnimateTo("spike", target, ui.Animation{Duration: SpikeFor, Ease: ui.EaseIn})
	if *full > 0 {
		holder.Height(*full * (1 - t))
	}
	holder.Opacity(1-t).Translate(Space12*t, 0)
	holder.Children(func() {
		ui.Row(c).Shrink(0).MinHeight(ListRow).Padding(Space8, Space12).Gap(Space10).AlignItems(ui.Center).Children(func() { rowBody(c, k, s) })
	})
	return leaving && t >= 0.999
}

func ListHead(c *ui.Context, k Colors, title string, extra func()) {
	ui.Row(c).Wrap().MinHeight(Control).Padding(0, ListEdge).Gap(Space8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(Body.Size).Bold().SingleLine()
		if extra != nil {
			extra()
		}
	})
}
