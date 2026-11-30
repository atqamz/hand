// Code generated from docs/tokens.json by `go generate ./internal/desktop/kit`; DO NOT EDIT.

package kit

import "github.com/egoist/mygo/ui"

type Colors struct {
	Accent     ui.Color
	AccentBG   ui.Color
	BG         ui.Color
	Backdrop   ui.Color
	Card       ui.Color
	FG         ui.Color
	Fail       ui.Color
	FailBG     ui.Color
	Hover      ui.Color
	Line       ui.Color
	LineStrong ui.Color
	Muted      ui.Color
	Neutral    ui.Color
	NeutralBG  ui.Color
	OnPrimary  ui.Color
	Panel      ui.Color
	Pass       ui.Color
	PassBG     ui.Color
	Primary    ui.Color
	Screen     ui.Color
	ScreenFG   ui.Color
	Shadow     ui.Color
	Shell      ui.Color
	ShellLine  ui.Color
	Ticket     ui.Color
	Wait       ui.Color
	WaitBG     ui.Color
	Tint       [12]ui.Color
}

func ColorsFor(dark bool) Colors {
	if dark {
		return Colors{
			Accent:     ui.Hex("#9dbbff"),
			AccentBG:   ui.Hex("#1a2947"),
			BG:         ui.Hex("#1a1e22"),
			Backdrop:   ui.RGBA(0, 0, 0, 0.32),
			Card:       ui.Hex("#23292e"),
			FG:         ui.Hex("#e8ebee"),
			Fail:       ui.Hex("#ff9ca0"),
			FailBG:     ui.Hex("#3b1a1e"),
			Hover:      ui.Hex("#21262b"),
			Line:       ui.Hex("#2b3137"),
			LineStrong: ui.Hex("#7a848e"),
			Muted:      ui.Hex("#b1b9c1"),
			Neutral:    ui.Hex("#b1b9c1"),
			NeutralBG:  ui.Hex("#23292e"),
			OnPrimary:  ui.Hex("#14171a"),
			Panel:      ui.Hex("#131619"),
			Pass:       ui.Hex("#5fcd89"),
			PassBG:     ui.Hex("#123020"),
			Primary:    ui.Hex("#e8ebee"),
			Screen:     ui.Hex("#0b0d0f"),
			ScreenFG:   ui.Hex("#d6dce2"),
			Shadow:     ui.RGBA(0, 0, 0, 0.55),
			Shell:      ui.Hex("#242a2f"),
			ShellLine:  ui.Hex("#323a41"),
			Ticket:     ui.Hex("#2e353b"),
			Wait:       ui.Hex("#f0b03a"),
			WaitBG:     ui.Hex("#33270e"),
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
		Accent:     ui.Hex("#1d55c4"),
		AccentBG:   ui.Hex("#e5edfc"),
		BG:         ui.Hex("#ffffff"),
		Backdrop:   ui.RGBA(0, 0, 0, 0.32),
		Card:       ui.Hex("#e6eaed"),
		FG:         ui.Hex("#14171a"),
		Fail:       ui.Hex("#c0182b"),
		FailBG:     ui.Hex("#fde9eb"),
		Hover:      ui.Hex("#f1f3f5"),
		Line:       ui.Hex("#dce0e4"),
		LineStrong: ui.Hex("#6c757e"),
		Muted:      ui.Hex("#535b63"),
		Neutral:    ui.Hex("#535b63"),
		NeutralBG:  ui.Hex("#eceff1"),
		OnPrimary:  ui.Hex("#ffffff"),
		Panel:      ui.Hex("#eef1f3"),
		Pass:       ui.Hex("#16703a"),
		PassBG:     ui.Hex("#e2f2e7"),
		Primary:    ui.Hex("#14171a"),
		Screen:     ui.Hex("#111417"),
		ScreenFG:   ui.Hex("#d6dce2"),
		Shadow:     ui.RGBA(20, 23, 26, 0.12),
		Shell:      ui.Hex("#d3d9de"),
		ShellLine:  ui.Hex("#b3bbc2"),
		Ticket:     ui.Hex("#ffffff"),
		Wait:       ui.Hex("#8a5200"),
		WaitBG:     ui.Hex("#ffefcf"),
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
	Body    = Role{14, 20}
	Display = Role{22, 30}
	Heading = Role{18, 24}
	Message = Role{15, 24}
	Meta    = Role{12, 18}
	Title   = Role{15, 22}
)

const (
	StateEmptyWord = "idle"
	MonoAlphabet   = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	MonoUnknown    = '?'
)

var NeedWords = map[string]string{
	"long":  "Long turn",
	"nosup": "No supervisor",
	"quiet": "Quiet turn",
}

var NeedRefOrder = []string{"decision", "report", "attempt", "task"}
