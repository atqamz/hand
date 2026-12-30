// Code generated from docs/tokens.json by `go generate ./internal/desktop/kit`; DO NOT EDIT.

package kit

import "github.com/egoist/mygo/ui"

type Colors struct {
	Accent       ui.Color
	AccentBG     ui.Color
	Answer       ui.Color
	BG           ui.Color
	Backdrop     ui.Color
	Button       ui.Color
	Caption      ui.Color
	CaptionFG    ui.Color
	Card         ui.Color
	Chat         ui.Color
	ChatMuted    ui.Color
	DecisionBG   ui.Color
	DecisionLine ui.Color
	FG           ui.Color
	Fail         ui.Color
	FailBG       ui.Color
	Focus        ui.Color
	Here         ui.Color
	Hover        ui.Color
	Key          ui.Color
	Line         ui.Color
	LineStrong   ui.Color
	Muted        ui.Color
	Neutral      ui.Color
	NeutralBG    ui.Color
	OnPrimary    ui.Color
	Panel        ui.Color
	Pass         ui.Color
	PassBG       ui.Color
	Primary      ui.Color
	RowLine      ui.Color
	Say          ui.Color
	SayFG        ui.Color
	SayLine      ui.Color
	SayTime      ui.Color
	Screen       ui.Color
	ScreenFG     ui.Color
	ScreenMuted  ui.Color
	Shadow       ui.Color
	Shell        ui.Color
	ShellLine    ui.Color
	SignDecision ui.Color
	SignDone     ui.Color
	SignFail     ui.Color
	SignIdle     ui.Color
	SignReport   ui.Color
	SignWorking  ui.Color
	Ticket       ui.Color
	Wait         ui.Color
	WaitBG       ui.Color
	You          ui.Color
	YouFG        ui.Color
	YouLine      ui.Color
	YouTime      ui.Color
	Tint         [12]ui.Color
}

func ColorsFor(dark bool) Colors {
	if dark {
		return Colors{
			Accent:       ui.Hex("#93beff"),
			AccentBG:     ui.Hex("#1a2947"),
			Answer:       ui.Hex("#45536a"),
			BG:           ui.Hex("#121721"),
			Backdrop:     ui.RGBA(0, 0, 0, 0.32),
			Button:       ui.Hex("#354053"),
			Caption:      ui.Hex("#222b3a"),
			CaptionFG:    ui.Hex("#b5c0d1"),
			Card:         ui.Hex("#2b3546"),
			Chat:         ui.Hex("#1a212e"),
			ChatMuted:    ui.Hex("#a8b3c5"),
			DecisionBG:   ui.Hex("#2f2b47"),
			DecisionLine: ui.Hex("#7466a8"),
			FG:           ui.Hex("#e8ebf1"),
			Fail:         ui.Hex("#ffa591"),
			FailBG:       ui.Hex("#3c2529"),
			Focus:        ui.Hex("#8ab8ff"),
			Here:         ui.Hex("#222b39"),
			Hover:        ui.Hex("#283141"),
			Key:          ui.Hex("#2b3546"),
			Line:         ui.Hex("#2d3746"),
			LineStrong:   ui.Hex("#5f6d83"),
			Muted:        ui.Hex("#b4bdcc"),
			Neutral:      ui.Hex("#b4bdcc"),
			NeutralBG:    ui.Hex("#283141"),
			OnPrimary:    ui.Hex("#121721"),
			Panel:        ui.Hex("#1a212e"),
			Pass:         ui.Hex("#7fd2a0"),
			PassBG:       ui.Hex("#123020"),
			Primary:      ui.Hex("#e8ebf1"),
			RowLine:      ui.Hex("#242d3b"),
			Say:          ui.Hex("#283141"),
			SayFG:        ui.Hex("#edf0f5"),
			SayLine:      ui.Hex("#3d495c"),
			SayTime:      ui.Hex("#a9b4c6"),
			Screen:       ui.Hex("#0d1118"),
			ScreenFG:     ui.Hex("#e8ecf3"),
			ScreenMuted:  ui.Hex("#9ca8bc"),
			Shadow:       ui.RGBA(0, 0, 0, 0.55),
			Shell:        ui.Hex("#222b39"),
			ShellLine:    ui.Hex("#3d495c"),
			SignDecision: ui.Hex("#bda9f8"),
			SignDone:     ui.Hex("#7fd2a0"),
			SignFail:     ui.Hex("#ff8d76"),
			SignIdle:     ui.Hex("#a0abc0"),
			SignReport:   ui.Hex("#b5c4d9"),
			SignWorking:  ui.Hex("#7fc6e8"),
			Ticket:       ui.Hex("#283141"),
			Wait:         ui.Hex("#f0b03a"),
			WaitBG:       ui.Hex("#33270e"),
			You:          ui.Hex("#2d2b2b"),
			YouFG:        ui.Hex("#f6ecd4"),
			YouLine:      ui.Hex("#c2a358"),
			YouTime:      ui.Hex("#cdbb90"),
			Tint: [12]ui.Color{
				ui.Hex("#5b8fe0"),
				ui.Hex("#8b82ea"),
				ui.Hex("#b06fe3"),
				ui.Hex("#d955cc"),
				ui.Hex("#e0628f"),
				ui.Hex("#e06a5e"),
				ui.Hex("#c18a3c"),
				ui.Hex("#9aa13a"),
				ui.Hex("#6ea73d"),
				ui.Hex("#45ad50"),
				ui.Hex("#3fac7c"),
				ui.Hex("#3fa6b0"),
			},
		}
	}
	return Colors{
		Accent:       ui.Hex("#1a5fc4"),
		AccentBG:     ui.Hex("#e5edfc"),
		Answer:       ui.Hex("#d5e0e7"),
		BG:           ui.Hex("#ffffff"),
		Backdrop:     ui.RGBA(0, 0, 0, 0.32),
		Button:       ui.Hex("#e8eef2"),
		Caption:      ui.Hex("#d3e0e7"),
		CaptionFG:    ui.Hex("#3f4d61"),
		Card:         ui.Hex("#e3eaee"),
		Chat:         ui.Hex("#e2ecf1"),
		ChatMuted:    ui.Hex("#4c596c"),
		DecisionBG:   ui.Hex("#f1edfa"),
		DecisionLine: ui.Hex("#b6a6dd"),
		FG:           ui.Hex("#1a2333"),
		Fail:         ui.Hex("#b5301a"),
		FailBG:       ui.Hex("#fcece7"),
		Focus:        ui.Hex("#1a5fc4"),
		Here:         ui.Hex("#eaf1f4"),
		Hover:        ui.Hex("#e8eef2"),
		Key:          ui.Hex("#e3eaee"),
		Line:         ui.Hex("#d3dde3"),
		LineStrong:   ui.Hex("#8593a3"),
		Muted:        ui.Hex("#556174"),
		Neutral:      ui.Hex("#556174"),
		NeutralBG:    ui.Hex("#e8eef2"),
		OnPrimary:    ui.Hex("#ffffff"),
		Panel:        ui.Hex("#eaf1f4"),
		Pass:         ui.Hex("#1d7548"),
		PassBG:       ui.Hex("#e2f2e7"),
		Primary:      ui.Hex("#1a2333"),
		RowLine:      ui.Hex("#e3e9ed"),
		Say:          ui.Hex("#ffffff"),
		SayFG:        ui.Hex("#1a2333"),
		SayLine:      ui.Hex("#c8d5dc"),
		SayTime:      ui.Hex("#5c687b"),
		Screen:       ui.Hex("#1c2534"),
		ScreenFG:     ui.Hex("#eef2f7"),
		ScreenMuted:  ui.Hex("#b6c1d1"),
		Shadow:       ui.RGBA(26, 35, 51, 0.12),
		Shell:        ui.Hex("#e2ecf1"),
		ShellLine:    ui.Hex("#c8d5dc"),
		SignDecision: ui.Hex("#6546b8"),
		SignDone:     ui.Hex("#1d7548"),
		SignFail:     ui.Hex("#c5341d"),
		SignIdle:     ui.Hex("#5d697d"),
		SignReport:   ui.Hex("#3d4f68"),
		SignWorking:  ui.Hex("#1a6a92"),
		Ticket:       ui.Hex("#ffffff"),
		Wait:         ui.Hex("#8a5200"),
		WaitBG:       ui.Hex("#ffefcf"),
		You:          ui.Hex("#fbe8b8"),
		YouFG:        ui.Hex("#1a2333"),
		YouLine:      ui.Hex("#dfc67f"),
		YouTime:      ui.Hex("#69541a"),
		Tint: [12]ui.Color{
			ui.Hex("#407acc"),
			ui.Hex("#736ad7"),
			ui.Hex("#9f58d3"),
			ui.Hex("#ca38be"),
			ui.Hex("#ce4880"),
			ui.Hex("#cd4f44"),
			ui.Hex("#a1702b"),
			ui.Hex("#777f22"),
			ui.Hex("#4d8724"),
			ui.Hex("#258b2d"),
			ui.Hex("#24895f"),
			ui.Hex("#25848d"),
		},
	}
}

const (
	Badge      = 20
	Control    = 32
	Mast       = 48
	RadiusLG   = 10
	RadiusMD   = 6
	RadiusPill = 999
	RadiusSM   = 4
	RadiusXS   = 3
	Row        = 40
	RowLG      = 48
	RowSM      = 36
	Sheet      = 52
	Space10    = 10
	Space12    = 12
	Space14    = 14
	Space16    = 16
	Space2     = 2
	Space20    = 20
	Space24    = 24
	Space4     = 4
	Space6     = 6
	Space8     = 8
	Tap        = 44
)

var (
	Body    = Role{15, 20}
	Caption = Role{14, 19}
	Chat    = Role{16, 22}
	Display = Role{24, 30}
	Heading = Role{18, 24}
	Message = Role{16, 24}
	Meta    = Role{13, 18}
	Title   = Role{16, 22}
)

const (
	StateEmptyWord = "idle"
	MonoAlphabet   = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	MonoUnknown    = '?'
)

var NeedWords = map[string]string{
	"nosup": "No supervisor",
	"quiet": "Quiet turn",
}

var NeedRefOrder = []string{"decision", "report", "attempt", "task"}
