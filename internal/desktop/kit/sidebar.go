package kit

import "github.com/egoist/mygo/ui"

const (
	SidebarWidth = 184
	ListWidth    = 276
	SideRow      = Control + Space4
)

type NavItem struct {
	Key, Label     string
	Icon           *ui.SVG
	IconColor      ui.Color
	Current, Dot   bool
	Fleet          string
	Keys           string
	Status         string
	Link, LinkIcon string
	LinkFG         ui.Color
}

func (n NavItem) Name() string {
	name := n.Label
	if n.Link != "" {
		name += ", " + n.Link
	}
	if n.Status != "" {
		name += ", " + n.Status
	}
	return name
}

func Nav(c *ui.Context, k Colors, n NavItem) bool {
	el := ui.ButtonBase(c.Key(n.Key)).Cursor(ui.CursorPointer)
	el.MinHeight(SideRow).Padding(Space2, Space8).Gap(Space8).AlignItems(ui.Center).Radius(RadiusMD).Label(n.Name())
	if n.Current {
		el.Background(k.Here)
	}
	if n.Keys != "" {
		el.Description(KeysName(n.Keys))
	}
	el.Children(func() {
		icon := k.Muted
		if n.IconColor != (ui.Color{}) {
			icon = n.IconColor
		} else if n.Current {
			icon = k.FG
		}
		if n.Icon != nil {
			ui.Icon(c, n.Icon).TextColor(icon).Shrink(0)
		}
		name := func() ui.Element {
			t := ui.Text(c, n.Label).FontSize(Body.Size).TextColor(k.FG).SingleLine().Ellipsis("…").MinWidth(0)
			if n.Current {
				t.Bold()
			}
			return t
		}
		if n.Link != "" {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				name()
				ui.Row(c).Gap(Space4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, Sign(n.LinkIcon, 16)).Size(12, 12).TextColor(n.LinkFG)
					ui.Text(c, n.Link).FontSize(Meta.Size).TextColor(k.Muted).SingleLine().Ellipsis("…").MinWidth(0)
				})
			})
		} else {
			name().Grow(1)
		}
		if n.Fleet != "" && n.Status != "" {
			ui.Text(c, n.Status).FontSize(Meta.Size).TextColor(k.Muted).SingleLine().Ellipsis("…").Shrink(1).MaxWidth(72)
		}
		if n.Dot {
			ui.Box(c).Size(6, 6).Radius(RadiusPill).Background(k.Accent).Label("Working")
		}
		if n.Fleet != "" && n.Current {
			ui.Box(c).Absolute().Left(0).Top(Space8).Bottom(Space8).Width(3).Radius(RadiusXS).
				Background(k.Tint[TintOf(n.Fleet)]).Label("Current fleet")
		}
	})
	switch {
	case n.Keys != "":
		tooltip(c, k, el, n.Label+" · "+n.Keys)
	case n.Link != "":
		tooltip(c, k, el, n.Name())
	}
	return el.Clicked()
}

func tooltip(c *ui.Context, k Colors, el ui.Element, text string) {
	ui.TooltipBase(c, el, func(tip ui.Element) {
		tip.Padding(3, Space8).Radius(RadiusSM).Background(k.FG).TextColor(k.BG)
		tip.Children(func() { ui.Text(c, text).FontSize(Meta.Size) })
	})
}

func fleetTitle(c *ui.Context, k Colors, id, name string, role Role) ui.Element {
	title := ui.Text(c, name).FontSize(role.Size).FixedLineHeight(role.Line).Bold().SingleLine().Ellipsis("…").MinWidth(0)
	if id != "" {
		title.Description(FleetTip(id)).Focusable()
		ui.TooltipBase(c, title, func(tip ui.Element) {
			tip.Padding(3, Space8).Radius(RadiusSM).Background(k.FG).TextColor(k.BG)
			tip.Children(func() { ui.Text(c, FleetTip(id)).Font(Mono).FontSize(Meta.Size) })
		})
	}
	return title
}

func SectionHead(c *ui.Context, k Colors, text string, trailing func()) {
	ui.Row(c).MinHeight(Control).Padding(Space8, Space8, 0).Gap(Space4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, text).FontSize(Meta.Size).Bold().TextColor(k.Muted).SingleLine().Grow(1).MinWidth(0)
		if trailing != nil {
			trailing()
		}
	})
}

func FleetHead(c *ui.Context, k Colors, id, name string) {
	ui.Row(c).MinHeight(Control).Padding(Space8, Space8, 0).AlignItems(ui.Center).Children(func() {
		fleetTitle(c, k, id, name, Meta)
	})
}

func HeadButton(c *ui.Context, k Colors, key, icon, label string, current bool) bool {
	el := ui.ButtonBase(c.Key(key)).Size(Control, Control).Radius(RadiusMD).Justify(ui.Center).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(label).Shrink(0)
	ink := k.Muted
	if current {
		el.Background(k.Here)
		ink = k.FG
	}
	el.Children(func() { ui.Icon(c, Icon(icon)).TextColor(ink) })
	tooltip(c, k, el, label)
	return el.Clicked()
}

func CommandField(c *ui.Context, k Colors, hint, keys string) bool {
	el := ui.ButtonBase(c.Key("cmd:field")).Height(SideRow).Padding(0, Space6, 0, Space8).Gap(Space6).
		AlignItems(ui.Center).Radius(RadiusMD).Border(1, k.LineStrong).Background(k.BG).
		Cursor(ui.CursorPointer).Label("Go to a ref, a title or a document · " + KeysName(keys))
	el.Children(func() {
		ui.Icon(c, Icon("search")).Size(16, 16).TextColor(k.Muted).Shrink(0)
		ui.Text(c, hint).FontSize(Body.Size).TextColor(k.Muted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		Keys(c, k, keys)
	})
	return el.Clicked()
}

func Sidebar(c *ui.Context, k Colors, body, foot func()) {
	ui.Column(c).Width(SidebarWidth).Shrink(0).FillHeight().Background(k.BG).
		BorderWidth(0, 1, 0, 0).BorderColor(k.Line).Label("Sidebar").Children(func() {
		ui.Scroll(c.Key("sidebar")).Grow(1).MinHeight(0).Padding(Space8).Children(func() {
			ui.Column(c).Gap(Space2).Children(body)
		})
		ui.Column(c).Shrink(0).Gap(Space2).Padding(0, Space8, Space8).Children(foot)
	})
}

func TopBar(c *ui.Context, k Colors, id, name string, sign *ui.SVG, signColor ui.Color, tabs []Tab, pick func(string)) {
	ui.Column(c).Shrink(0).Background(k.BG).BorderWidth(0, 0, 1, 0).BorderColor(k.Line).
		Label("Masthead").Children(func() {
		ui.Box(c).Height(3).Background(k.Tint[TintOf(id)])
		ui.Row(c).Height(Mast).Padding(0, Space12).Gap(Space8).AlignItems(ui.Center).Children(func() {
			if sign != nil {
				ui.Icon(c, sign).TextColor(signColor).Shrink(0)
			}
			fleetTitle(c, k, id, name, Title)
			ui.Spacer(c)
			ui.Row(c).Shrink(0).Gap(Space4).AlignItems(ui.Center).Label("Tabs").Children(func() {
				for _, t := range tabs {
					pill(c, k, t, pick)
				}
			})
		})
	})
}

func pill(c *ui.Context, k Colors, t Tab, pick func(string)) {
	el := ui.ButtonBase(c.Key(t.Key)).Height(Row).Padding(0, Space12).Gap(Space6).Justify(ui.Center).
		AlignItems(ui.Center).Radius(RadiusMD).Cursor(ui.CursorPointer).Label(t.Label)
	if t.Current {
		el.Background(k.Here)
	}
	el.Children(func() {
		if t.Icon != nil {
			ink := k.Muted
			if t.IconColor != (ui.Color{}) {
				ink = t.IconColor
			}
			ui.Icon(c, t.Icon).TextColor(ink).Shrink(0)
		}
		text := ui.Text(c, t.Label).FontSize(Body.Size).TextColor(k.FG).SingleLine()
		if t.Current {
			text.Bold()
		}
		if t.Count > 0 {
			CountPill(c, itoa(t.Count), t.CountBG, t.CountFG)
		}
		if t.Dot {
			ui.Box(c).Size(6, 6).Radius(RadiusPill).Background(k.Accent).Label("Working")
		}
	})
	if el.Clicked() && pick != nil {
		pick(t.Key)
	}
}
