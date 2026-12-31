package kit

import (
	"hash/fnv"
	"strconv"

	"github.com/egoist/mygo/ui"
)

const (
	BoardWidth = 900
	Measure    = 880
	TabHeight  = 40
	SheetWidth = 300
	RefWidth   = 52
)

func Ref(c *ui.Context, text string, fg ui.Color) ui.Element {
	if text == "" {
		return ui.Box(c).Width(RefWidth).Shrink(0)
	}
	return ui.Text(c, text).Font(Mono).FontSize(Meta.Size).TextColor(fg).FontFeatures("tnum").
		SingleLine().Ellipsis("…").Width(RefWidth).Shrink(0)
}

func TintOf(id string) int {
	if id == "" {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return int(h.Sum32() % uint32(len(Colors{}.Tint)))
}

func FleetTip(id string) string { return "Fleet ID " + id }

func CountPill(c *ui.Context, text string, bg, fg ui.Color) {
	ui.Row(c).Height(Badge).MinWidth(Badge).Padding(0, 5).Radius(RadiusPill).Background(bg).
		Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		ui.Text(c, text).FontSize(Meta.Size).Bold().TextColor(fg).FontFeatures("tnum")
	})
}

type Tab struct {
	Key, Label, Keys string
	Icon             *ui.SVG
	IconColor        ui.Color
	Current          bool
	Count            int
	CountBG, CountFG ui.Color
	Dot              bool
}

func itoa(n int) string { return strconv.Itoa(n) }

func Tabs(c *ui.Context, k Colors, tabs []Tab, pick func(string)) {
	ui.Row(c).Height(TabHeight).BorderWidth(1, 0, 0, 0).BorderColor(k.Line).Label("Tabs").Children(func() {
		for _, t := range tabs {
			tab := t
			fg := k.Muted
			if tab.Current {
				fg = k.FG
			}
			el := ui.ButtonBase(c.Key(tab.Key)).Grow(1).Height(TabHeight).
				Justify(ui.Center).AlignItems(ui.Center).Gap(Space6).
				Background(k.BG).Cursor(ui.CursorPointer).Label(tab.Label)
			el.Children(func() {
				ui.Text(c, tab.Label).FontSize(Body.Size).Bold().TextColor(fg).SingleLine()
				if tab.Count > 0 {
					CountPill(c, itoa(tab.Count), tab.CountBG, tab.CountFG)
				}
				if tab.Dot {
					ui.Box(c).Size(6, 6).Radius(RadiusPill).Background(k.Accent).Label("Working")
				}
				if tab.Current {
					ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(2).Background(k.FG)
				}
			})
			if el.Clicked() && pick != nil {
				pick(tab.Key)
			}
		}
	})
}

func NavSheet(c *ui.Context, k Colors, open *bool, body func()) bool {
	el := ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		backdrop.Background(k.Backdrop).AlignItems(ui.Start)
		w, _ := c.Size()
		panel.Absolute().Left(0).Top(0).Bottom(0).Width(min(SheetWidth, w*.86)).
			Background(k.Panel).BorderWidth(0, 1, 0, 0).BorderColor(k.Line).
			Label("Pages and fleets")
		panel.Children(func() {
			ui.Scroll(c).Grow(1).Padding(Space16, Space12, Space16, Space16).Children(func() {
				ui.Column(c).Gap(Space2).Children(body)
			})
		})
	})
	return el.Dismissed()
}

func FieldLabel(c *ui.Context, k Colors, text string) {
	ui.Text(c, text).FontSize(Meta.Size).Bold().TextColor(k.Muted).Padding(Space4, 0, 0)
}

func Form(c *ui.Context, k Colors, body func()) {
	ui.Column(c).Gap(Space8).Padding(Space12, 0, 0).BorderWidth(1, 0, 0, 0).
		BorderColor(k.Line).Children(body)
}

func MenuPanel(c *ui.Context, k Colors, panel ui.Element, width, height float32) {
	panel.Width(width).MaxHeight(height).Margin(Space6, 0, 0, 0).Padding(Space12).
		Gap(Space8).Radius(RadiusLG).Background(k.BG).Border(1, k.Line).
		Shadow(0, 8, 24, 0, k.Shadow)
}

type Option struct{ Value, Label string }

func Select(c *ui.Context, k Colors, value *string, options []Option) ui.Element {
	return selectField(c, k, "", value, options, nil)
}

func SelectScrolling(c *ui.Context, k Colors, value *string, options []Option, state *ui.ScrollState) ui.Element {
	return selectField(c, k, "", value, options, state)
}

func SelectLabel(c *ui.Context, k Colors, label string, value *string, options []Option) ui.Element {
	return selectField(c, k, label, value, options, nil)
}

func selectField(c *ui.Context, k Colors, name string, value *string, options []Option, state *ui.ScrollState) ui.Element {
	sel := ui.SelectBase(c, value)
	label := ""
	for _, o := range options {
		if o.Value == *value {
			label = o.Label
		}
	}
	trigger := sel.Trigger.Height(Control).Padding(0, Space10).Gap(Space8).Radius(RadiusMD).
		Border(1, k.LineStrong).Background(k.BG).Justify(ui.SpaceBetween).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(label)
	trigger.Children(func() {
		if name != "" {
			ui.Text(c, name).FontSize(Meta.Size).Bold().TextColor(k.Muted).Shrink(0)
		}
		ui.Text(c, label).FontSize(Body.Size).SingleLine().Ellipsis("…").Grow(1)
		ui.Icon(c, Icon("chevron")).TextColor(k.Muted)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Padding(Space4).Radius(RadiusMD).Background(k.BG).Border(1, k.Line).
			Shadow(0, 6, 20, 0, k.Shadow)
		_, h := c.Size()
		b := sel.Trigger.Bounds()
		room := max(max(b.Y, float32(h)-(b.Y+b.H))-4-2*Space4-2, 0)
		scroll := ui.Scroll(c).MaxHeight(room)
		if state != nil {
			if state.MaxY == 0 && float32(len(options))*Control > room {
				row := float32(0)
				for i, o := range options {
					if o.Value == *value {
						row = float32(i)
						break
					}
				}
				state.Y = min(row*Control, max(row*Control-(room-Control), 0))
			}
			scroll.TrackScroll(state)
		}
		scroll.Children(func() {
			for _, o := range options {
				option := o
				item := sel.Item(option.Value).Height(Control).Padding(0, Space10).Radius(RadiusSM).
					Cursor(ui.CursorPointer).Label(option.Label)
				if item.Highlighted() {
					item.Background(k.Hover)
				}
				item.Children(func() {
					ui.Text(c, option.Label).FontSize(Body.Size).SingleLine().Ellipsis("…")
				})
			}
		})
	})
	if state != nil && !sel.Open() {
		*state = ui.ScrollState{}
	}
	return trigger
}

func RoundDown(c *ui.Context, k Colors, key, label string) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Size(Control, Control).
		Radius(RadiusPill).Border(1, k.LineStrong).Background(k.BG).Justify(ui.Center).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).KeepFocus().Label(label)
	b.Children(func() { ui.Icon(c, Icon("down")).TextColor(k.FG) })
	return b
}

func Button(c *ui.Context, k Colors, key, label string, width float32, disabled bool) bool {
	return ButtonElement(c, k, key, label, width, disabled).Clicked()
}

func ButtonElement(c *ui.Context, k Colors, key, label string, width float32, disabled bool) ui.Element {
	return labeled(c, k, key, label, label, width, disabled)
}

func LabeledButton(c *ui.Context, k Colors, key, text, label string, width float32, disabled bool) bool {
	return labeled(c, k, key, text, label, width, disabled).Clicked()
}

func labeled(c *ui.Context, k Colors, key, text, label string, width float32, disabled bool) ui.Element {
	el := ui.ButtonBase(c.Key(key)).Height(Control).Padding(0, Space10).Radius(RadiusMD).
		Border(1, k.LineStrong).Background(k.BG).Justify(ui.Center).AlignItems(ui.Center).
		Disabled(disabled).Cursor(ui.CursorPointer).Label(label)
	if width > 0 {
		el.Width(width)
	}
	el.Children(func() {
		ui.Text(c, text).FontSize(Body.Size).TextColor(k.FG).SingleLine()
	})
	return el
}

func PrimaryButton(c *ui.Context, k Colors, key, label string, width float32, disabled bool) bool {
	return PrimaryElement(c, k, key, label, width, disabled).Clicked()
}

func PrimaryElement(c *ui.Context, k Colors, key, label string, width float32, disabled bool) ui.Element {
	el := ui.ButtonBase(c.Key(key)).Height(Control).Padding(0, Space10).Radius(RadiusMD).
		Background(k.Primary).Justify(ui.Center).AlignItems(ui.Center).
		Disabled(disabled).Cursor(ui.CursorPointer).Label(label)
	if width > 0 {
		el.Width(width)
	}
	el.Children(func() {
		ui.Text(c, label).FontSize(Body.Size).Bold().TextColor(k.OnPrimary).SingleLine()
	})
	return el
}

func TextButton(c *ui.Context, k Colors, key, label string) bool {
	el := ui.ButtonBase(c.Key(key)).Height(Control).Padding(0, Space8).Radius(RadiusSM).
		Background(ui.Transparent).Cursor(ui.CursorPointer).AlignItems(ui.Center).Label(label)
	el.Children(func() {
		ui.Text(c, label).FontSize(Body.Size).TextColor(k.Accent).SingleLine()
	})
	return el.Clicked()
}

func Field(c *ui.Context, k Colors, label, placeholder string, value *string) {
	ui.Row(c).Height(Control).Grow(1).MinWidth(110).Padding(0, Space10).Gap(Space8).
		Radius(RadiusMD).Border(1, k.LineStrong).Background(k.BG).AlignItems(ui.Center).
		Label(label).Children(func() {
		ui.Text(c, label).FontSize(Meta.Size).Bold().TextColor(k.Muted).Shrink(0)
		ui.TextInput(c, value).Grow(1).MinWidth(0).Placeholder(placeholder).FontSize(Body.Size).
			BorderWidth(0, 0, 0, 0).Background(ui.Transparent).Padding(0)
	})
}
