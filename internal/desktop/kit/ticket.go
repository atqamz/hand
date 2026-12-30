package kit

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	TicketWidth  = 212
	TicketGap    = Space10
	TicketHeight = 111
	RowHeight    = Control + Space8
	RowGap       = Space6
	StripHeight  = 34
	SpikeFor     = 180 * time.Millisecond
)

type TicketTone int

const (
	TicketCalm TicketTone = iota
	TicketWait
	TicketFail
	TicketAsk
)

type TicketSpec struct {
	Key   string
	Word  string
	Ref   string
	Age   string
	Title string
	Slug  string
	Tone  TicketTone
	Focus bool
	Inert bool
	Label string
	Menu  func(m *ui.Menu)
}

func toneInk(k Colors, t TicketTone) (fill, ink ui.Color) {
	switch t {
	case TicketFail:
		return k.Fail, k.Ticket
	case TicketWait:
		return k.WaitBG, k.Wait
	case TicketAsk:
		return k.DecisionBG, k.SignDecision
	}
	return k.NeutralBG, k.Neutral
}

func ticketBody(c *ui.Context, k Colors, s TicketSpec) {
	fill, ink := toneInk(k, s.Tone)
	ui.Row(c).Gap(Space8).AlignItems(ui.Center).Padding(Space6, Space10).
		BorderWidth(0, 0, 1, 0).BorderColor(k.Line).Children(func() {
		ui.Box(c).Padding(0, Space6).Height(Badge - 4).Radius(RadiusXS).Background(fill).
			Justify(ui.Center).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, s.Word).FontSize(Meta.Size).Bold().TextColor(ink).SingleLine()
		})
		ui.Text(c, s.Ref).Font(Mono).FontSize(Meta.Size).Bold().TextColor(k.FG).FontFeatures("tnum").SingleLine()
		ui.Box(c).Grow(1)
		if s.Age != "" {
			ui.Text(c, s.Age).Font(Mono).FontSize(Meta.Size).TextColor(k.Muted).FontFeatures("tnum").SingleLine()
		}
	})
	ui.Text(c, s.Title).FontSize(Body.Size).Bold().MaxLines(2).Ellipsis("…").Padding(Space8, Space10, 0)
	if s.Slug != "" {
		ui.Text(c, s.Slug).FontSize(Meta.Size).TextColor(k.Muted).SingleLine().Ellipsis("…").Padding(Space2, Space10, 0)
	}
	ui.Box(c).Height(Space10)
}

func ticketCard(el ui.Element, k Colors, focus bool) {
	el.Width(TicketWidth).Shrink(0).Background(k.Ticket).Radius(RadiusSM).Clip().
		Shadow(0, 1, 3, 0, k.Shadow)
	if focus {
		el.Border(2, k.Accent)
	} else {
		el.Border(1, k.Line)
	}
}

func Ticket(c *ui.Context, k Colors, s TicketSpec) bool {
	el := ui.ButtonBase(c.Key("ticket:" + s.Key)).Column().AlignItems(ui.Stretch).Justify(ui.Start).Label(s.Label)
	ticketCard(el, k, s.Focus)
	if !s.Inert {
		el.Cursor(ui.CursorPointer)
	}
	if s.Menu != nil {
		el = el.ContextMenu(s.Menu)
	}
	el.Children(func() { ticketBody(c, k, s) })
	return el.Clicked() && !s.Inert
}

func TicketRow(c *ui.Context, k Colors, s TicketSpec) bool {
	fill, ink := toneInk(k, s.Tone)
	el := ui.ButtonBase(c.Key("ticket:"+s.Key)).MinHeight(RowHeight).AlignItems(ui.Center).Gap(Space8).
		Padding(0, Space10).Background(k.Ticket).Radius(RadiusSM).Shadow(0, 1, 3, 0, k.Shadow).Label(s.Label)
	if s.Focus {
		el.Border(2, k.Accent)
	} else {
		el.Border(1, k.Line)
	}
	if !s.Inert {
		el.Cursor(ui.CursorPointer)
	}
	if s.Menu != nil {
		el = el.ContextMenu(s.Menu)
	}
	el.Children(func() {
		ui.Box(c).Padding(0, Space6).Height(Badge - 4).Radius(RadiusXS).Background(fill).
			Justify(ui.Center).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, s.Word).FontSize(Meta.Size).Bold().TextColor(ink).SingleLine()
		})
		ui.Text(c, s.Ref).Font(Mono).FontSize(Meta.Size).Bold().TextColor(k.FG).FontFeatures("tnum").SingleLine().Shrink(0)
		ui.Text(c, s.Title).FontSize(Body.Size).Bold().SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if s.Age != "" {
			ui.Text(c, s.Age).Font(Mono).FontSize(Meta.Size).TextColor(k.Muted).FontFeatures("tnum").SingleLine().Shrink(0)
		}
	})
	return el.Clicked() && !s.Inert
}

func TicketGhost(c *ui.Context, k Colors, s TicketSpec, leaving bool) (done bool) {
	holder := ui.Row(c.Key("ghost:" + s.Key)).Shrink(0).Clip().AlignItems(ui.Start)
	target := float32(0)
	if leaving {
		target = 1
	}
	t := holder.AnimateTo("spike", target, ui.Animation{Duration: SpikeFor, Ease: ui.EaseIn})
	holder.Width(TicketWidth*(1-t)).Opacity(1-t).Translate(0, -Space12*t)
	holder.Children(func() {
		el := ui.Column(c).AlignItems(ui.Stretch)
		ticketCard(el, k, false)
		el.Children(func() { ticketBody(c, k, s) })
	})
	return leaving && t >= 0.999
}

type StripChip struct {
	Key   string
	Ref   string
	Text  string
	Age   string
	Tone  TicketTone
	Icon  *ui.SVG
	Label string
	Menu  func(m *ui.Menu)
}

func (s StripChip) ink(k Colors) ui.Color {
	switch s.Tone {
	case TicketFail:
		return k.Fail
	case TicketWait:
		return k.Wait
	case TicketAsk:
		return k.SignDecision
	}
	return k.Neutral
}

func Strip(c *ui.Context, k Colors, title string, chips func(), right func()) {
	ui.Row(c).Height(StripHeight).Shrink(0).Gap(Space12).AlignItems(ui.Center).Padding(0, Space14).
		Background(k.Shell).BorderWidth(0, 0, 1, 0).BorderColor(k.ShellLine).Label(title).Children(func() {
		ui.Text(c, title).FontSize(Meta.Size).Bold().TextColor(k.FG).SingleLine()
		chips()
		ui.Box(c).Grow(1)
		right()
	})
}

func StripButton(c *ui.Context, k Colors, s StripChip) bool {
	el := ui.ButtonBase(c.Key("strip:" + s.Key)).Height(Control).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(s.Label)
	if s.Menu != nil {
		el = el.ContextMenu(s.Menu)
	}
	el.Children(func() {
		ui.Row(c).Height(22).Padding(0, Space8).Gap(Space6).AlignItems(ui.Center).
			Radius(RadiusSM).Background(k.Ticket).Shadow(0, 1, 2, 0, k.Shadow).Children(func() {
			ui.Icon(c, s.Icon).TextColor(s.ink(k))
			ui.Text(c, s.Ref).Font(Mono).FontSize(Meta.Size).Bold().TextColor(k.FG).FontFeatures("tnum").SingleLine()
			if s.Text != "" {
				ui.Text(c, s.Text).FontSize(Meta.Size).TextColor(k.FG).SingleLine().Ellipsis("…").MaxWidth(200)
			}
			if s.Age != "" {
				ui.Text(c, s.Age).Font(Mono).FontSize(Meta.Size).TextColor(k.Muted).FontFeatures("tnum").SingleLine()
			}
		})
	})
	return el.Clicked()
}
