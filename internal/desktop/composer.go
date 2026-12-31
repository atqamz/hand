package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	composerMax  = 760
	draftNoteTop = -9
	draftNoteX   = 14
)

func composerMargin(pane float32) float32 {
	return max(float32(kit.Space16), (pane-composerMax)/2)
}

func (a *App) composer(c *ui.Context, k kit.Colors, p palette, pane, taken float32) {
	m := composerMargin(pane)
	box := ui.Column(c).Key("composer").Label("Composer").MaxWidth(composerMax).
		Margin(0, m, kit.Space16).Padding(kit.Space4, kit.Space4, kit.Space8).
		Radius(kit.RadiusLG).Background(k.BG).Border(1, k.LineStrong)
	if a.attachSay != "" {
		c.Announce(a.attachSay)
		a.attachSay = ""
	}
	box.Children(func() {
		a.latest(c, k)
		_, viewport := c.Size()
		clip := c.Services()
		var message ui.Element
		ui.Row(c).FillWidth().AlignItems(ui.End).Wrap().Justify(ui.End).Bind(&a.fieldBox).Children(func() {
			message = ui.TextAreaBase(c, &a.Draft).Label("Message the supervisor").Placeholder("Message the supervisor").
				Lines(1, composerLines(viewport, taken)).FixedLineHeight(kit.Body.Line).
				Grow(1).MinWidth(0).MinHeight(kit.Tap).Padding(kit.Space8, kit.Space10).Disabled(a.Busy).
				TextColor(k.FG).PlaceholderColor(k.Muted).
				OnChange(func() {
					delete(a.unsure, a.Fleet.ID)
					a.saveDraft()
				}).
				OnPaste(func(text string) bool { return text == "" && a.pasteImage(clip) }).
				OnTextKey(func(key ui.TextKey) bool {
					if !keySend.is(key.Mods, key.Key) {
						return false
					}
					a.Draft = key.Text()
					a.saveDraft()
					a.Send()
					return true
				})
			if basis := a.composerBasis(c, message); basis > 0 {
				message.Basis(basis)
			}
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Padding(0, kit.Space6, kit.Space4, 0).Children(func() {
				if kit.IconButton(c, k, "composer:attach", "Attach files", "attach") {
					a.PickFiles()
				}
				if key := a.sendKeyHint(pane); key != "" {
					kit.Keys(c, k, key)
				}
				a.sendButton(c, k)
			})
		})
		a.composing = message.Composing()
		a.keepComposerFocus(message)
		if message.FocusWithin() {
			a.typingIn = typingChat
			a.sec.focusNext = false
		}
		if a.focusComposer {
			message.Focus()
			a.focusComposer = false
			a.typingIn = typingChat
		}
		a.chipRow(c, k, message)
		if a.DraftErr != "" {
			ui.Text(c, a.DraftErr).FontSize(kit.Meta.Size).TextColor(p.fail).Padding(0, kit.Space10)
		}
		if a.SendErr != "" {
			ui.Column(c).Gap(kit.Space2).Padding(0, kit.Space10, kit.Space4).Children(func() {
				ui.Text(c, "The action did not go through").FontSize(kit.Meta.Size).Bold().TextColor(p.fail)
				ui.Text(c, a.SendErr).FontSize(kit.Meta.Size).TextColor(p.fail)
			})
		}
		a.composerHint(c, k, p)
		if note := a.draftNote(); note != "" {
			ui.Text(c, note).Absolute().Top(draftNoteTop).Right(draftNoteX).
				Padding(0, kit.Space6).Background(k.BG).FontSize(kit.Meta.Size).TextColor(k.Muted).SingleLine()
		}
	})
	if box.FocusWithin() {
		box.BorderColor(k.Accent).Shadow(0, 0, 0, 1, k.Accent)
	}
	a.composerH = box.Bounds().H
}

type composerPlace struct{ narrow, split, viewer bool }

func (a *App) keepComposerFocus(message ui.Element) {
	at := composerPlace{a.narrow, a.splitFits(), a.viewerOpen()}
	moved := at != a.composerAt && at.viewer == a.composerAt.viewer
	a.composerAt = at
	switch {
	case moved && a.composerWas:
		message.Focus()
		message.SetTextSelection(a.caretFrom, a.caretTo)
		a.composerHeld = true
	case message.FocusWithin():
		a.composerHeld = true
		a.caretFrom, a.caretTo = message.TextSelection()
	}
}

func (a *App) composerBasis(c *ui.Context, message ui.Element) float32 {
	a.composerTall = message.Composing() && (a.composerTall || message.Bounds().H > kit.Tap)
	switch {
	case a.composerTall || strings.ContainsAny(a.Draft, "\n\r\u2028\u2029"):
		return composerMax
	case a.Draft == "":
		return 0
	}
	width, _ := c.MeasureText(0, ui.Span{Text: strings.ReplaceAll(a.Draft, "\t", "        ") + "|"})
	return width + 2*kit.Space10
}

func (a *App) composerRim() float32 {
	if a.Status.ComposerHint == "" {
		return composerRim
	}
	return composerRim + kit.Meta.Line + kit.Space4
}

func composerLines(viewport, taken float32) int {
	if viewport <= 0 {
		viewport = 760
	}
	lines := int((min(viewport*.4, viewport-taken) - 2*kit.Space8) / kit.Body.Line)
	return max(lines, 1)
}

func (a *App) composerHint(c *ui.Context, k kit.Colors, p palette) {
	hint := strings.Replace(a.Status.ComposerHint, " in Needs", "", 1)
	if hint == "" {
		return
	}
	ui.Row(c).FillWidth().Padding(0, kit.Space10, kit.Space4).Children(func() { a.composerHintText(c, k, p, hint) })
}

func (a *App) composerHintText(c *ui.Context, k kit.Colors, p palette, hint string) {
	if a.blockedHint() {
		link := ui.ButtonBase(c.Key("composer:blocked")).Grow(1).MinWidth(0).Cursor(ui.CursorPointer).Label(hint)
		link.Children(func() {
			ui.Text(c, hint).FontSize(kit.Meta.Size).FixedLineHeight(kit.Meta.Line).TextColor(k.Accent).
				MinWidth(0).Grow(1).Wrap()
		})
		if link.Clicked() {
			a.openBlockedNeed()
		}
		return
	}
	ui.Text(c, hint).FontSize(kit.Meta.Size).FixedLineHeight(kit.Meta.Line).TextColor(p.neutral).
		MinWidth(0).Grow(1).Wrap()
}

func (a *App) blockedHint() bool {
	sup := a.Status.Supervisor
	return a.known() && sup != nil && sup.Blocked
}

func (a *App) openBlockedNeed() {
	if a.Screen != BoardScreen {
		a.Show(BoardScreen)
	}
	if a.narrow {
		a.chooseTab(tabChat)
	}
	for _, n := range a.visibleNeeds() {
		if n.Kind == "blocked" && a.needOpens(n) {
			a.chooseNeed(needKey(n))
			a.needReveal = needKey(n)
			return
		}
	}
}

func (a *App) sendKeyHint(pane float32) string {
	if pane < 520 {
		return ""
	}
	return keySend.label(a.Apple)
}

func (a *App) draftNote() string {
	if note := a.attachingNote(); note != "" {
		return note
	}
	if n := a.orphanToken(); n > 0 {
		return fmt.Sprintf("[attachment %d] has no file", n)
	}
	if a.attachNote != "" {
		return a.attachNote
	}
	if a.Draft == "" && len(a.Chips) == 0 {
		return ""
	}
	if a.draftRestored {
		return "Draft restored"
	}
	if a.draftAt.IsZero() {
		return ""
	}
	return "Draft saved " + a.draftAt.Format("15:04")
}

func (a *App) startFormInHead() bool {
	return a.known() && headShowsResume(a.Status.Supervisor)
}

func (a *App) sendStyle(k kit.Colors) (bg, fg, edge ui.Color) {
	if a.startFormInHead() {
		return k.BG, k.FG, k.LineStrong
	}
	return k.Primary, k.OnPrimary, ui.Transparent
}

func (a *App) sendButton(c *ui.Context, k kit.Colors) {
	label := "Send"
	if a.Busy {
		label = "Sending…"
	}
	bg, fg, edge := a.sendStyle(k)
	_, names := a.readyChips()
	disabled := a.Busy || a.attaching() > 0 || strings.TrimSpace(a.Draft) == "" && len(names) == 0
	if disabled {
		bg, fg, edge = k.BG, k.Muted, k.Line
	}
	b := ui.ButtonBase(c.Key("composer:send")).Height(kit.Control).Padding(0, kit.Space12).
		Radius(kit.RadiusMD).Background(bg).Border(1, edge).Justify(ui.Center).AlignItems(ui.Center).
		Disabled(disabled).Cursor(ui.CursorPointer).Label(label)
	b.Children(func() {
		ui.Text(c, label).FontSize(kit.Body.Size).TextColor(fg).Bold().SingleLine()
	})
	if b.Clicked() {
		a.Send()
	}
}
