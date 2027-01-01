package desktop

import (
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

func (a *App) signInView(c *ui.Context, k kit.Colors, p palette) {
	now := a.si.now
	c.Announce(a.si.say)
	a.si.say = ""
	screen := signInScreen(now.Screen)
	program := harnessName(now.Harness)
	ui.Scroll(c).Key("sign-in-scroll").Shrink(1).MinHeight(0).Padding(kit.Space20, a.pageMargin(c), 0).Children(func() {
		ui.Column(c).Gap(kit.Space16).Children(func() {
			a.signInHead(c, k, p)
			box := ui.ScrollHorizontal(c).Key("sign-in-screen").Background(p.screen).Radius(kit.RadiusMD).Border(2, p.screen).
				Padding(kit.Space10).Label(program + "'s sign-in screen")
			if now.Running {
				box.Focusable().FocusRing(false)
			} else if a.si.typing {
				a.si.leave = true
			}
			if a.si.focus {
				a.si.focus = false
				if now.Running {
					box.Focus()
				} else {
					a.si.leave = true
				}
			}
			a.si.typing = now.Running && box.Focused()
			if a.si.typing {
				a.typingIn = typingForm
				box.Border(2, k.Accent)
			}
			svc := c.Services()
			if now.Running {
				box.HandleInput(func(ev ui.InputEvent) bool { return a.signInTyped(svc, ev) })
				caret := ui.Rect{X: kit.Space10, Y: kit.Space10, W: 1, H: signInLine}
				if at := now.Cursor; at != nil {
					caret.X, caret.Y = caret.X+screenWidth(c, at.Column), caret.Y+float32(at.Line)*signInLine
				}
				box.TextCaret(caret)
			}
			box.Children(func() {
				cells := ui.Column(c).Shrink(0).MinWidth(screenWidth(c, signInCols))
				if !now.Running {
					cells.Selectable()
				}
				cells.Children(func() { a.drawSignInScreen(c, p, screen, now.Cursor, a.si.typing) })
			})
		})
	})
	ui.Column(c).Shrink(0).Gap(kit.Space8).Padding(kit.Space12, a.pageMargin(c), kit.Space16).Children(func() {
		for _, why := range []string{a.si.err, a.si.refused} {
			if why != "" {
				ui.Text(c, why).FontSize(kit.Body.Size).TextColor(p.fail)
			}
		}
		ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
			hint := "Your keys go to " + program + ". F6 moves the focus out of the screen."
			switch {
			case !now.Running:
				hint = ""
			case !a.si.typing:
				hint = "F6 moves the focus into the screen."
			}
			ui.Text(c, hint).FontSize(kit.Meta.Size).TextColor(p.neutral).Grow(1).MinWidth(0)
			var first ui.Element
			again := !now.Running && !now.SignedIn
			if again {
				text := "Try again"
				if a.si.starting != "" {
					text = "Starting…"
				}
				first = kit.ButtonElement(c, k, "sign-in-again", text, 0, a.si.starting != "" || a.si.ending)
				if first.Clicked() {
					a.startSignIn(now.Harness, now.Account)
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
			stop := kit.ButtonElement(c, k, "sign-in-stop", end, 0, a.si.ending || a.si.starting != "")
			if stop.Clicked() {
				a.stopSignIn()
			}
			if !again {
				first = stop
			}
			if a.si.leave {
				a.si.leave = false
				first.Focus()
			}
		})
		ui.Text(c, "Hand passes your keys on and keeps nothing of this screen: no file, no log, no history.").
			FontSize(kit.Meta.Size).TextColor(p.neutral)
	})
}

func (a *App) signInHead(c *ui.Context, k kit.Colors, p palette) {
	now := a.si.now
	who := shareLabel(now.Harness, now.Account)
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
	ui.Text(c, now.about()).FontSize(kit.Body.Size)
}

func (a *App) signInKeys(c *ui.Context) bool {
	if a.si.now == nil || a.Screen != AccountsScreen {
		a.si.typing = false
		return true
	}
	if keySignIn.pressed(c) {
		if a.si.typing {
			a.si.leave = true
		} else {
			a.si.focus = true
		}
	}
	return !a.si.typing
}

var signInKeyNames = map[ui.Key]string{
	ui.KeyEnter: "enter", ui.KeyEscape: "escape", ui.KeyTab: "tab", ui.KeyBackspace: "backspace", ui.KeyDelete: "delete",
	ui.KeyUp: "up", ui.KeyDown: "down", ui.KeyLeft: "left", ui.KeyRight: "right",
	ui.KeyHome: "home", ui.KeyEnd: "end", ui.KeyPageUp: "pageup", ui.KeyPageDown: "pagedown",
}

func (a *App) signInTyped(svc ui.Services, ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputText:
		a.typeSignIn(SignInStep{Text: Secret(plainKeys(ev.Text))})
		return true
	case ui.InputCompose:
		return true
	case ui.InputCommand:
		if ev.Text == "paste" {
			a.typeSignIn(SignInStep{Paste: Secret(svc.ReadClipboard())})
		}
		return ev.Text == "paste"
	case ui.InputKeyDown:
	default:
		return false
	}
	letter, pressed := ev.Key >= ui.KeyA && ev.Key <= ui.KeyZ, chord{ev.Mods, ev.Key}
	switch {
	case slices.Contains(keySignInPaste.shown(a.Apple), pressed):
		a.typeSignIn(SignInStep{Paste: Secret(svc.ReadClipboard())})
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
