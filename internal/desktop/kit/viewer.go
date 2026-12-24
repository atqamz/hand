package kit

import "github.com/egoist/mygo/ui"

const (
	ViewerMax      = 1200
	ViewerColumns  = 1000
	ViewerAside    = 300
	ViewerAsideGap = 40
	ViewerTop      = Control + 12
	SupStrip       = 40

	AttemptLane  = 28
	AttemptBar   = 12
	AttemptLabel = 120
	AttemptSpan  = 72
	AttemptMin   = 4
)

type ViewerOptions struct {
	Name      string
	Strip     string
	Wide      bool
	OnBack    func()
	OnClose   func()
	OnChanged func()
	Changing  bool
	Notice    func(*ui.Context)
	Body      func(*ui.Context)
	Keys      func(ui.Element) ui.Element
}

func ViewerPage(c *ui.Context, k Colors, v ViewerOptions) {
	outer := ui.Column(c).Grow(1).MinHeight(0).MinWidth(0).Background(k.BG).Label(v.Name)
	if v.Keys != nil {
		outer = v.Keys(outer)
	}
	outer.Children(func() {
		viewerTop(c, k, v)
		ui.Column(c).Grow(1).MinHeight(0).MinWidth(0).AlignItems(ui.Center).Children(func() {
			col := ui.Column(c).Grow(1).MinHeight(0).FillWidth()
			if !v.Wide {
				col.MaxWidth(ViewerMax)
			}
			col.Children(func() {
				if v.Notice != nil {
					v.Notice(c)
				}
				v.Body(c)
			})
		})
	})
}

func viewerTop(c *ui.Context, k Colors, v ViewerOptions) {
	ui.Row(c).MinHeight(ViewerTop).Padding(Space6, Space8).Justify(ui.Center).
		AlignItems(ui.Center).Background(k.Panel).
		BorderWidth(0, 0, 1, 0).BorderColor(k.Line).Children(func() {
		inner := ui.Row(c).FillWidth().Gap(Space8).AlignItems(ui.Center)
		if !v.Wide {
			inner.MaxWidth(ViewerMax)
		}
		inner.Children(func() {
			back := ui.ButtonBase(c.Key("viewer:back")).Size(Control, Control).Radius(RadiusMD).
				Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("Back")
			back.Children(func() { ui.Icon(c, Icon("back")).TextColor(k.FG) })
			if back.Clicked() && v.OnBack != nil {
				v.OnBack()
			}
			strip := v.Strip
			if strip == "" {
				strip = v.Name
			}
			ui.Text(c, strip).Font(Mono).FontSize(Meta.Size).TextColor(k.FG).
				SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if v.OnChanged != nil && Button(c, k, "viewer:changed", "Changed, reload", 0, v.Changing) {
				v.OnChanged()
			}
			close := ui.ButtonBase(c.Key("viewer:close")).Size(Control, Control).Radius(RadiusMD).
				Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Label("Close the viewer")
			close.Children(func() { ui.Icon(c, Icon("close")).TextColor(k.FG) })
			if close.Clicked() && v.OnClose != nil {
				v.OnClose()
			}
		})
	})
}
