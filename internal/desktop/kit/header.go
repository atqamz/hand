package kit

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

const (
	HeaderHeight = Mast + TabHeight
	CommandWidth = 280
)

func Header(c *ui.Context, k Colors, id, name string, tabs []Tab, pick func(string), field, trailing func()) {
	tint := k.Tint[TintOf(id)]
	ui.Column(c).Height(HeaderHeight).Background(k.Shell).BorderWidth(0, 0, 1, 0).BorderColor(k.ShellLine).
		Label("Header").Children(func() {
		ui.Box(c).Height(3).Background(tint)
		ui.Row(c).Grow(1).Padding(0, Space16).Gap(Space12).AlignItems(ui.Center).Children(func() {
			title := ui.Text(c, name).FontSize(Title.Size).LineHeight(Title.Line).Bold().SingleLine().Ellipsis("…")
			if id != "" {
				title.Description(FleetTip(id)).Focusable()
				ui.TooltipBase(c, title, func(tip ui.Element) {
					tip.Padding(3, Space8).Radius(RadiusSM).Background(k.FG).TextColor(k.BG)
					tip.Children(func() { ui.Text(c, FleetTip(id)).Font(Mono).FontSize(Meta.Size) })
				})
			}
			ui.Spacer(c)
			if field != nil {
				field()
			}
		})
		ui.Row(c).Height(TabHeight).Padding(0, Space8).AlignItems(ui.Center).Label("Sections").Children(func() {
			for _, t := range tabs {
				sectionTab(c, k, t, pick)
			}
			ui.Spacer(c)
			trailing()
		})
	})
}

func sectionTab(c *ui.Context, k Colors, t Tab, pick func(string)) {
	fg := k.Muted
	if t.Current {
		fg = k.FG
	}
	name := t.Label
	if t.Count > 0 {
		name = fmt.Sprintf("%s, %d waiting", t.Label, t.Count)
	}
	el := ui.ButtonBase(c.Key(t.Key)).Height(TabHeight).Padding(0, Space12).Gap(Space6).
		AlignItems(ui.Center).Background(ui.Transparent).Cursor(ui.CursorPointer).Label(name)
	if t.Keys != "" {
		el.Description(KeysName(t.Keys))
	}
	el.Children(func() {
		ui.Text(c, t.Label).FontSize(Body.Size).Bold().TextColor(fg).SingleLine()
		if t.Count > 0 {
			countPill(c, fmt.Sprint(t.Count), t.CountBG, t.CountFG)
		}
		if t.Dot {
			ui.Box(c).Size(6, 6).Radius(RadiusPill).Background(k.Accent).Label("Working")
		}
		if t.Current {
			ui.Box(c).Absolute().Left(Space8).Right(Space8).Bottom(0).Height(2).Background(k.FG)
		}
	})
	if t.Keys != "" {
		ui.TooltipBase(c, el, func(tip ui.Element) {
			tip.Padding(3, Space8).Radius(RadiusSM).Background(k.FG).TextColor(k.BG)
			tip.Children(func() { ui.Text(c, t.Label+" · "+t.Keys).FontSize(Meta.Size) })
		})
	}
	if el.Clicked() && pick != nil {
		pick(t.Key)
	}
}

func CommandField(c *ui.Context, k Colors, hint, keys string) bool {
	el := ui.ButtonBase(c.Key("cmd:field")).Width(CommandWidth).Height(Control).Padding(0, Space8).Gap(Space8).
		AlignItems(ui.Center).Radius(RadiusMD).Border(1, k.LineStrong).Background(k.BG).
		Cursor(ui.CursorPointer).Label("Go to a ref, a title or a document · " + KeysName(keys))
	el.Children(func() {
		ui.Icon(c, Icon("search")).Size(16, 16).TextColor(k.Muted)
		ui.Text(c, hint).FontSize(Body.Size).TextColor(k.Muted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		Keys(c, k, keys)
	})
	return el.Clicked()
}
