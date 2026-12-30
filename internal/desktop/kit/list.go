package kit

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	ListRow  = 56
	SpikeFor = 180 * time.Millisecond
)

type RowSpec struct {
	Key    string
	Sign   *ui.SVG
	Ink    ui.Color
	Title  string
	Strong bool
	Note   string
	Line   string
	Focus  bool
	Inert  bool
	Grab   bool
	Reveal bool
	Short  bool
	Label  string
	Menu   func(m *ui.Menu)
}

func rowBody(c *ui.Context, k Colors, s RowSpec) {
	if s.Sign != nil {
		ui.Icon(c, s.Sign).TextColor(s.Ink).Shrink(0).Margin(Space2, 0, 0)
	}
	ui.Column(c).Grow(1).MinWidth(0).Gap(Space2).AlignItems(ui.Stretch).Children(func() {
		lines := 2
		if s.Short {
			lines = 1
		}
		title := ui.Text(c, s.Title).FontSize(Body.Size).FixedLineHeight(Body.Line).MaxLines(lines).Ellipsis("…")
		if s.Strong {
			title.Bold()
		}
		if s.Note != "" {
			ui.Text(c, s.Note).FontSize(Meta.Size).TextColor(k.Muted).SingleLine().Ellipsis("…")
		}
		ui.Text(c, s.Line).FontSize(Meta.Size).TextColor(k.Muted).FontFeatures("tnum").SingleLine().Ellipsis("…")
	})
}

func ListItem(c *ui.Context, k Colors, s RowSpec) bool {
	clicked := false
	ui.Column(c.Key("item:" + s.Key)).Shrink(0).AlignItems(ui.Stretch).Children(func() {
		el := ui.ButtonBase(c.Key(s.Key)).MinHeight(ListRow).Padding(Space6, Space10).Gap(Space8).
			AlignItems(ui.Start).Justify(ui.Start).Radius(RadiusMD).Label(s.Label)
		if s.Focus {
			el.Border(2, k.Accent)
		} else {
			el.Border(2, ui.Color{})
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
		if s.Reveal {
			el.ScrollIntoView()
		}
		el.Children(func() { rowBody(c, k, s) })
		clicked = el.Clicked() && !s.Inert
		ui.Box(c).Height(1).Margin(0, Space12).Background(k.RowLine)
	})
	return clicked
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
		ui.Row(c).Shrink(0).MinHeight(ListRow).Padding(Space8, Space12).Gap(Space8).Children(func() { rowBody(c, k, s) })
	})
	return leaving && t >= 0.999
}

func ListHead(c *ui.Context, k Colors, title string, extra func()) {
	ui.Row(c).Wrap().MinHeight(Control).Padding(0, Space12).Gap(Space8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(Body.Size).Bold().SingleLine()
		if extra != nil {
			extra()
		}
	})
}
