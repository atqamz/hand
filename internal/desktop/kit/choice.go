package kit

import "github.com/egoist/mygo/ui"

type Choice struct {
	Value       string
	Key         string
	Label       string
	Note        func()
	Recommended bool
	Long        bool
	Picked      bool
	Answer      bool
	Disabled    bool
	Record      bool
	Picture     func()
	At          *ui.Handle
	Show        bool
}

func ChoiceList(c *ui.Context, k Colors, choices []Choice, multi bool) (picked string) {
	if len(choices) == 0 {
		return ""
	}
	list := ui.Column(c).Border(1, k.Line).Radius(RadiusLG).Background(k.BG).Clip().Label("Options")
	list.Children(func() {
		for i, choice := range choices {
			var row ui.Element
			if choice.Record {
				row = ui.Row(c.Key("choice:" + choice.Value)).Opacity(0.5)
			} else {
				row = ui.ButtonBase(c.Key("choice:" + choice.Value)).Disabled(choice.Disabled)
			}
			row.MinHeight(RowLG).Padding(Space12, Space14).Gap(Space12).AlignItems(ui.Start)
			if choice.Picked {
				row.Background(k.You)
			}
			if i > 0 {
				row.Padding(Space12-1, Space14, Space12).BorderWidth(1, 0, 0, 0).BorderColor(k.Line)
			}
			live := !choice.Record && !choice.Disabled
			if live {
				row.Cursor(ui.CursorPointer)
			}
			if choice.Show {
				row.ScrollIntoView()
			}
			row.Children(func() {
				shape := float32(RadiusPill)
				if multi {
					shape = float32(RadiusSM)
				}
				circle := ui.Row(c).Size(24, 24).Radius(shape).
					Justify(ui.Center).AlignItems(ui.Center)
				fg := k.Muted
				if choice.Picked {
					circle.Background(k.Screen).Border(1, k.Screen)
					fg = k.ScreenFG
				} else {
					circle.Background(k.BG).Border(1, k.LineStrong)
				}
				circle.Children(func() {
					ui.Text(c, choice.Key).Font(Mono).FontSize(Meta.Size).Bold().TextColor(fg)
				})
				ui.Column(c).Gap(Space2).Grow(1).MinWidth(0).Children(func() {
					line := ui.Row(c).Gap(Space12).AlignItems(ui.Center)
					if choice.At != nil {
						line.Bind(choice.At)
					}
					if choice.Show {
						line.ScrollIntoView()
					}
					line.Children(func() {
						label := ui.Text(c, choice.Label).FontSize(Body.Size).Grow(1).MinWidth(0)
						if !choice.Long {
							label.Bold()
						}
						switch {
						case choice.Answer:
							ui.Badge(c, "Your answer").Background(k.AccentBG).TextColor(k.Accent)
						case choice.Recommended:
							ui.Badge(c, "Recommended").Background(k.PassBG).TextColor(k.Pass)
						}
					})
					if choice.Note != nil {
						choice.Note()
					}
					if choice.Picture != nil {
						choice.Picture()
					}
				})
			})
			if live && row.Clicked() {
				picked = choice.Value
			}
		}
	})
	return picked
}
