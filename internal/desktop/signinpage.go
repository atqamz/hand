package desktop

import (
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const signInStopWidth = 112

func (a *App) signInView(c *ui.Context, k kit.Colors, p palette) {
	now := a.si.now
	ended := !now.Running && !now.SignedIn
	c.Announce(a.si.say)
	a.si.say = ""
	grid := signInScreen(now.Screen)
	program := harnessName(now.Harness)
	var link ui.Element
	linked := false
	ui.Scroll(c).Key("sign-in-scroll").Shrink(1).MinHeight(0).Padding(kit.Space20, a.pageMargin(c), 0).Children(func() {
		ui.Column(c).Gap(kit.Space16).Children(func() {
			a.signInHead(c, k, p)
			screen := ui.ScrollHorizontal(c).Key("sign-in-screen").Background(p.screen).Radius(kit.RadiusMD).Border(2, p.screen).
				Padding(kit.Space10).Label(program + "'s sign-in screen")
			if now.Running || ended {
				screen.Focusable().FocusRing(ended)
			}
			if a.si.focus {
				a.si.focus = false
				if now.Running || ended && !a.si.toLink {
					screen.Focus()
				} else {
					a.si.leave = true
				}
			}
			a.si.typing = now.Running && screen.Focused()
			if a.si.typing {
				a.typingIn = typingForm
				screen.Border(2, k.Accent)
			}
			svc := c.Services()
			if now.Running {
				screen.HandleInput(func(ev ui.InputEvent) bool { return a.signInTyped(svc, grid, ev) })
				caret := ui.Rect{X: kit.Space10, Y: kit.Space10, W: 1, H: signInLine}
				if at := now.Cursor; at != nil {
					caret.X, caret.Y = caret.X+screenWidth(c, at.Column), caret.Y+float32(at.Line)*signInLine
				}
				screen.TextCaret(caret)
			}
			screen.Children(func() {
				cells := ui.Column(c).Shrink(0).MinWidth(screenWidth(c, signInCols))
				if now.Running {
					width := screenWidth(c, 1)
					cells.HandleInput(func(ev ui.InputEvent) bool { return a.signInPointed(svc, grid, width, ev) })
				} else {
					cells.Selectable()
				}
				cells.Children(func() {
					link, linked = a.drawSignInScreen(c, p, grid, now.Cursor, a.si.typing)
				})
			})
		})
	})
	ui.Column(c).Shrink(0).Gap(kit.Space8).Padding(kit.Space12, a.pageMargin(c), kit.Space16).Children(func() {
		for _, why := range []string{a.si.err, a.si.refused} {
			if why != "" {
				ui.Text(c, why).FontSize(kit.Body.Size).TextColor(p.fail)
			}
		}
		ui.Row(c).Gap(kit.Space12).MinHeight(2 * kit.Meta.Line).AlignItems(ui.Center).Children(func() {
			hint := "Your keys go to " + program + ". F6 moves the focus out of the screen."
			switch {
			case ended:
				hint = now.ended()
			case !now.Running:
				hint = ""
			case !a.si.typing:
				hint = "F6 moves the focus into the screen."
			}
			ui.Text(c, hint).FontSize(kit.Meta.Size).TextColor(p.neutral).Grow(1).MinWidth(0)
			var again ui.Element
			if ended {
				text := "Try again"
				if a.si.starting != "" {
					text = "Starting…"
				}
				again = kit.ButtonElement(c, k, "sign-in-again", text, 0, a.si.starting != "" || a.si.ending)
				if again.Clicked() {
					a.startSignIn(now.Harness, now.Account, now.Machine)
				}
			}
			end := "Cancel sign-in"
			switch {
			case a.si.ending:
				end = "Closing…"
			case now.SignedIn:
				end = "Finish"
			case !now.Running:
				end = "Close"
			}
			stop := kit.ButtonElement(c, k, "sign-in-stop", end, signInStopWidth, a.si.ending || a.si.starting != "")
			if stop.Clicked() {
				a.stopSignIn()
			}
			if a.si.leave {
				switch {
				case a.si.toLink && linked:
					link.Focus()
				case ended:
					again.Focus()
				default:
					stop.Focus()
				}
				a.si.leave, a.si.toLink = false, false
			}
		})
		ui.Text(c, "Hand passes your keys on and keeps nothing of this screen: no file, no log, no history.").
			FontSize(kit.Meta.Size).TextColor(p.neutral)
	})
}

func (a *App) signInHead(c *ui.Context, k kit.Colors, p palette) {
	now := a.si.now
	who := accountOn(now.Harness, now.Account, now.Machine)
	sign, tone, word := kit.SignWorking, k.SignWorking, "signing in"
	switch {
	case now.SignedIn:
		sign, tone, word = kit.SignDone, k.Pass, "signed in"
	case !now.Running:
		sign, tone, word = kit.SignWait, p.wait, "ended, not signed in"
	}
	ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "Sign in to "+who).FontSize(kit.Display.Size).Bold().SingleLine().Ellipsis("…").Tooltip(who).Grow(1).MinWidth(0)
		ui.Row(c).Gap(kit.Space4).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Icon(c, kit.Sign(sign, 16)).TextColor(tone)
			ui.Text(c, word).FontSize(kit.Meta.Size).Bold().TextColor(tone).SingleLine()
		})
	})
	ui.Text(c, now.about()).FontSize(kit.Body.Size).MinHeight(2 * kit.Body.Line)
}

func (a *App) signInShown() bool { return a.si.now != nil && a.Screen == AccountsScreen }

func (a *App) signInKeys(c *ui.Context) bool {
	if !a.signInShown() {
		a.si.typing, a.si.onLink = false, false
		return true
	}
	if keySignIn.pressed(c) {
		if a.si.typing {
			a.si.leave, a.si.toLink = true, true
		} else {
			a.si.focus, a.si.toLink = true, !a.si.now.Running
		}
	}
	return !a.si.typing
}

var signInKeyNames = map[ui.Key]string{
	ui.KeyEnter: "enter", ui.KeyEscape: "escape", ui.KeyTab: "tab", ui.KeyBackspace: "backspace", ui.KeyDelete: "delete",
	ui.KeyUp: "up", ui.KeyDown: "down", ui.KeyLeft: "left", ui.KeyRight: "right",
	ui.KeyHome: "home", ui.KeyEnd: "end", ui.KeyPageUp: "pageup", ui.KeyPageDown: "pagedown",
}

func (a *App) signInTyped(svc ui.Services, g signInGrid, ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputText:
		a.typeSignIn(SignInStep{Text: Secret(plainKeys(ev.Text))})
		return true
	case ui.InputCompose:
		return true
	case ui.InputCommand:
		switch ev.Text {
		case "copy":
			a.copySignIn(svc, g)
		case "paste":
			a.typeSignIn(SignInStep{Paste: Secret(svc.ReadClipboard())})
		default:
			return false
		}
		return true
	case ui.InputKeyDown:
	default:
		return false
	}
	letter, pressed := ev.Key >= ui.KeyA && ev.Key <= ui.KeyZ, chord{ev.Mods, ev.Key}
	switch {
	case slices.Contains(keySignInPaste.shown(a.Apple), pressed):
		a.typeSignIn(SignInStep{Paste: Secret(svc.ReadClipboard())})
		return true
	case slices.Contains(keySignInCopy.shown(a.Apple), pressed):
		a.copySignIn(svc, g)
		return true
	case ev.Mods&ui.Super != 0, ev.Mods&(ui.Ctrl|ui.Alt) == ui.Ctrl|ui.Alt:
		return false
	case signInKeyNames[ev.Key] != "":
		name := signInKeyNames[ev.Key]
		if name == "tab" && ev.Mods&ui.Shift != 0 {
			name = "backtab"
		}
		a.typeSignIn(SignInStep{Key: name})
		return true
	case letter && ev.Mods&ui.Ctrl != 0:
		a.typeSignIn(SignInStep{Text: Secret(rune(ev.Key - ui.KeyA + 1))})
		return true
	}
	return ev.Key == ui.KeySpace && ev.Mods&^ui.Shift == 0
}

func plainKeys(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

func (a *App) signInMark() (from, to [2]int) {
	from, to = a.si.press, a.si.mark
	if slices.Compare(from[:], to[:]) > 0 {
		from, to = to, from
	}
	return from, to
}

func (a *App) copySignIn(svc ui.Services, g signInGrid) {
	if a.si.marked {
		svc.WriteClipboard(g.text(a.signInMark()))
	}
}

func (a *App) signInPointed(svc ui.Services, g signInGrid, width float32, ev ui.InputEvent) bool {
	at := [2]int{min(max(int(ev.Y/signInLine), 0), signInRows-1), min(max(int(ev.X/width), 0), signInCols-1)}
	switch {
	case ev.Kind == ui.InputPointerDown && ev.Button == 0:
		a.si.press, a.si.mark, a.si.marked, a.si.focus = at, at, false, true
		return true
	case ev.Kind == ui.InputPointerDown && ev.Button == 2 && a.Linux:
		a.si.focus = true
		a.typeSignIn(SignInStep{Paste: Secret(svc.ReadClipboard())})
		return true
	case ev.Kind == ui.InputPointerMove && ev.Button == 0:
		a.si.mark, a.si.marked = at, a.si.marked || at != a.si.press
		return true
	case ev.Kind == ui.InputPointerUp && ev.Button == 0:
		if link := g.link(at); link != "" && !a.si.marked {
			svc.OpenURL(link)
		}
		return true
	}
	return false
}
