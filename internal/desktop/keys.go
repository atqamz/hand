package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

type chord struct {
	Mods ui.Modifiers
	Key  ui.Key
}

type shortcut struct {
	Group    string
	Does     string
	Chords   []chord
	Text     string
	CmdApple bool

	AppleOnly, OtherOnly, Unlisted, LinuxUnlisted []chord
}

const (
	groupAnywhere = "Anywhere"
	groupPage     = "On an open page"
	groupDoc      = "On a document page"
	groupFind     = "In the find box"
	groupGo       = "In the go-to box"
	groupDecision = "On an open decision"
	groupMessage  = "In the message box"
	groupHelp     = "In this list"
	groupRail     = "Pages"
	groupTickets  = "On the waiting tickets"
	groupSignIn   = "On a sign-in"
)

var (
	keyHelp = shortcut{Group: groupAnywhere, Does: "Show this list", Chords: []chord{{ui.Shift, ui.KeySlash}, {0, ui.KeyF1}},
		LinuxUnlisted: []chord{{ui.Shift, ui.KeySlash}}}
	keyCommand   = shortcut{Group: groupAnywhere, Does: "Go to a ref, a title or a document", Chords: []chord{{ui.Cmd, ui.KeyK}}}
	keyComposer  = shortcut{Group: groupAnywhere, Does: "Focus the message box", Chords: []chord{{0, ui.KeyM}}}
	keyZoomIn    = shortcut{Group: groupAnywhere, Does: "Zoom in", Chords: []chord{{ui.Ctrl, ui.KeyEqual}, {ui.Ctrl | ui.Shift, ui.KeyEqual}}}
	keyZoomOut   = shortcut{Group: groupAnywhere, Does: "Zoom out", Chords: []chord{{ui.Ctrl, ui.KeyMinus}}}
	keyZoomReset = shortcut{Group: groupAnywhere, Does: "Reset the zoom", Chords: []chord{{ui.Ctrl, ui.Key0}}}

	keyBack = shortcut{Group: groupPage, Does: "Back one page; from the first page, close it",
		Chords:    []chord{{ui.Alt, ui.KeyLeft}, {ui.Super, ui.KeyBracketLeft}, {0, ui.KeyBack}},
		AppleOnly: []chord{{ui.Super, ui.KeyBracketLeft}}, OtherOnly: []chord{{ui.Alt, ui.KeyLeft}},
		Unlisted: []chord{{0, ui.KeyBack}}}
	keyClosePage = shortcut{Group: groupPage, Does: "Close all open pages", Chords: []chord{{0, ui.KeyEscape}}}
	keyFind      = shortcut{Group: groupDoc, Does: "Find in the document", Chords: []chord{{ui.Cmd, ui.KeyF}, {0, ui.KeySlash}}}
	keyPrevDoc   = shortcut{Group: groupDoc, Does: "Open the previous document in this folder", Chords: []chord{{0, ui.KeyBracketLeft}}}
	keyNextDoc   = shortcut{Group: groupDoc, Does: "Open the next document in this folder", Chords: []chord{{0, ui.KeyBracketRight}}}
	keyCopyRow   = shortcut{Group: groupDoc, Does: "Copy the chosen table row", Chords: []chord{{ui.Cmd, ui.KeyC}}}

	keyFindNext  = shortcut{Group: groupFind, Does: "Next match", Chords: []chord{{0, ui.KeyEnter}}}
	keyFindPrev  = shortcut{Group: groupFind, Does: "Previous match", Chords: []chord{{ui.Shift, ui.KeyEnter}}}
	keyFindClear = shortcut{Group: groupFind, Does: "Clear the search; with nothing typed, close the page", Chords: []chord{{0, ui.KeyEscape}}}

	keyGoNext = shortcut{Group: groupGo, Does: "Next match", Chords: []chord{{0, ui.KeyDown}}}
	keyGoPrev = shortcut{Group: groupGo, Does: "Previous match", Chords: []chord{{0, ui.KeyUp}}}
	keyGoOpen = shortcut{Group: groupGo, Does: "Open the match", Chords: []chord{{0, ui.KeyEnter}}}

	keyChoose = shortcut{Group: groupDecision, Does: "Pick the option with that key", Text: "1–9, A–Z"}
	keyAnswer = shortcut{Group: groupDecision, Does: "Send the picked answer", Chords: []chord{{0, ui.KeyEnter}}}

	keyAnswerPaste = shortcut{Group: groupDecision, Does: "Attach the copied picture to the answer", Chords: []chord{{ui.Cmd, ui.KeyV}}}

	keySend = shortcut{Group: groupMessage, Does: "Send the message", Chords: []chord{{ui.Ctrl, ui.KeyEnter}, {ui.Super, ui.KeyEnter}}}

	keyPageBoard     = shortcut{Group: groupRail, CmdApple: true, Does: "Open the Chat", Chords: []chord{{ui.Ctrl, ui.Key1}, {ui.Super, ui.Key1}}}
	keyPageTasks     = shortcut{Group: groupRail, CmdApple: true, Does: "Open Tasks", Chords: []chord{{ui.Ctrl, ui.Key2}, {ui.Super, ui.Key2}}}
	keyPageSkills    = shortcut{Group: groupRail, CmdApple: true, Does: "Open Skills", Chords: []chord{{ui.Ctrl, ui.Key3}, {ui.Super, ui.Key3}}}
	keyPageAlerts    = shortcut{Group: groupRail, CmdApple: true, Does: "Open Alerts", Chords: []chord{{ui.Ctrl, ui.Key4}, {ui.Super, ui.Key4}}}
	keyPageChat      = shortcut{Group: groupRail, CmdApple: true, Does: "Open the Conversation", Chords: []chord{{ui.Ctrl, ui.Key5}, {ui.Super, ui.Key5}}}
	keyPageCompanion = shortcut{Group: groupRail, CmdApple: true, Does: "Open the Companion page", Chords: []chord{{ui.Ctrl, ui.Key6}, {ui.Super, ui.Key6}}}

	keyTicketNext = shortcut{Group: groupTickets, Does: "Focus the next ticket", Chords: []chord{{0, ui.KeyK}}}
	keyTicketPrev = shortcut{Group: groupTickets, Does: "Focus the previous ticket", Chords: []chord{{0, ui.KeyJ}}}
	keyTicketPick = shortcut{Group: groupTickets, Does: "Press the answer with that number on the open ticket", Text: "1–9",
		Chords: []chord{{0, ui.Key1}, {0, ui.Key2}, {0, ui.Key3}, {0, ui.Key4}, {0, ui.Key5}, {0, ui.Key6}, {0, ui.Key7}, {0, ui.Key8}, {0, ui.Key9}}}
	keyTicketRead   = shortcut{Group: groupTickets, Does: "Mark the focused report read", Chords: []chord{{0, ui.KeyA}}}
	keyTicketOpen   = shortcut{Group: groupTickets, Does: "Open or close the focused ticket", Chords: []chord{{0, ui.KeyEnter}}}
	keyTicketUnfold = shortcut{Group: groupTickets, Does: "Open the folded ticket", Chords: []chord{{0, ui.KeyEscape}}}

	keySignIn      = shortcut{Group: groupSignIn, Does: "Move the focus out of the screen, and back into it", Chords: []chord{{0, ui.KeyF6}}}
	keySignInPaste = shortcut{Group: groupSignIn, Does: "Paste into the screen",
		Chords:    []chord{{ui.Ctrl, ui.KeyV}, {ui.Super, ui.KeyV}, {ui.Ctrl | ui.Shift, ui.KeyV}, {ui.Shift, ui.KeyInsert}},
		OtherOnly: []chord{{ui.Ctrl | ui.Shift, ui.KeyV}, {ui.Shift, ui.KeyInsert}}}
	keySignInCopy = shortcut{Group: groupSignIn, Does: "Copy the marked text", Chords: []chord{{ui.Ctrl | ui.Shift, ui.KeyC}, {ui.Super, ui.KeyC}},
		AppleOnly: []chord{{ui.Super, ui.KeyC}}, OtherOnly: []chord{{ui.Ctrl | ui.Shift, ui.KeyC}}}
	keySignInLink = shortcut{Group: groupSignIn, Does: "Open the focused link", Chords: []chord{{0, ui.KeyEnter}}}

	keyHelpClose = shortcut{Group: groupHelp, Does: "Close this list", Chords: []chord{{ui.Shift, ui.KeySlash}, {0, ui.KeyF1}, {0, ui.KeyEscape}},
		LinuxUnlisted: []chord{{ui.Shift, ui.KeySlash}}}
)

var shortcuts = []shortcut{
	keyHelp, keyCommand, keyComposer, keyZoomIn, keyZoomOut, keyZoomReset,
	keyBack, keyClosePage, keyFind, keyPrevDoc, keyNextDoc, keyCopyRow,
	keyFindNext, keyFindPrev, keyFindClear,
	keyGoNext, keyGoPrev, keyGoOpen,
	keyChoose, keyAnswer, keyAnswerPaste,
	keyTicketNext, keyTicketPrev, keyTicketPick, keyTicketRead, keyTicketOpen, keyTicketUnfold,
	keySend,
	keyPageBoard, keyPageTasks, keyPageSkills, keyPageAlerts, keyPageChat, keyPageCompanion,
	keySignIn, keySignInPaste, keySignInCopy, keySignInLink,
	keyHelpClose,
}

func (s shortcut) is(mods ui.Modifiers, key ui.Key) bool {
	for _, ch := range s.Chords {
		if ch.Mods == mods && ch.Key == key {
			return true
		}
	}
	return false
}

func (s shortcut) pressed(c *ui.Context) bool {
	for _, ch := range s.Chords {
		if c.Shortcut(ch.Mods, ch.Key) {
			return true
		}
	}
	return false
}

func (s shortcut) pressedIn(el ui.Element) bool {
	for _, ch := range s.Chords {
		if el.Shortcut(ch.Mods, ch.Key) {
			return true
		}
	}
	return false
}

func (s shortcut) nth(c *ui.Context) (int, bool) {
	for i, ch := range s.Chords {
		if c.Shortcut(ch.Mods, ch.Key) {
			return i, true
		}
	}
	return 0, false
}

func (s shortcut) bound(apple bool) []chord {
	if !s.CmdApple || apple {
		return s.Chords
	}
	var out []chord
	for _, ch := range s.Chords {
		if ch.Mods&ui.Super == 0 {
			out = append(out, ch)
		}
	}
	return out
}

func (s shortcut) pressedOn(c *ui.Context, apple bool) bool {
	for _, ch := range s.bound(apple) {
		if c.Shortcut(ch.Mods, ch.Key) {
			return true
		}
	}
	return false
}

func (s shortcut) on(e ui.Element, fn func()) ui.Element {
	for _, ch := range s.Chords {
		e = e.OnShortcut(ch.Mods, ch.Key, fn)
	}
	return e
}

var keyNames = map[ui.Key]string{
	ui.KeyEscape: "Esc", ui.KeyF1: "F1", ui.KeyF6: "F6", ui.KeyInsert: "Insert", ui.KeyEnter: "Enter", ui.KeySlash: "/", ui.KeyEqual: "=", ui.KeyMinus: "-",
	ui.Key0: "0", ui.Key1: "1", ui.Key2: "2", ui.Key3: "3", ui.Key4: "4", ui.Key5: "5", ui.Key6: "6", ui.Key7: "7", ui.Key8: "8", ui.Key9: "9", ui.KeyA: "A", ui.KeyB: "B", ui.KeyC: "C", ui.KeyF: "F", ui.KeyJ: "J", ui.KeyK: "K", ui.KeyM: "M", ui.KeyV: "V", ui.KeyLeft: "←", ui.KeyUp: "↑", ui.KeyDown: "↓", ui.KeyBack: "Back", ui.KeyBracketLeft: "[", ui.KeyBracketRight: "]",
}

var shiftedNames = map[ui.Key]string{ui.KeySlash: "?", ui.KeyEqual: "+"}

func (ch chord) parts() []string {
	mods, name := ch.Mods, keyNames[ch.Key]
	if shifted, ok := shiftedNames[ch.Key]; ok && mods&ui.Shift != 0 {
		mods, name = mods&^ui.Shift, shifted
	}
	var out []string
	if mods&ui.Ctrl != 0 {
		out = append(out, "Ctrl")
	}
	if mods&ui.Alt != 0 {
		out = append(out, "Alt")
	}
	if mods&ui.Shift != 0 {
		out = append(out, "Shift")
	}
	if mods&ui.Super != 0 {
		out = append(out, "⌘")
	}
	return append(out, name)
}

func (s shortcut) has(ch chord) bool {
	for _, o := range s.Chords {
		if o == ch {
			return true
		}
	}
	return false
}

func (s shortcut) shown(apple bool) []chord {
	var out []chord
	for _, ch := range s.Chords {
		switch {
		case slices.Contains(s.Unlisted, ch), !apple && slices.Contains(s.AppleOnly, ch), apple && slices.Contains(s.OtherOnly, ch):
		case ch.Mods&ui.Super != 0 && s.has(chord{ch.Mods&^ui.Super | ui.Ctrl, ch.Key}):
			if apple {
				out = append(out, ch)
			}
		case ch.Mods&ui.Ctrl != 0 && s.has(chord{ch.Mods&^ui.Ctrl | ui.Super, ch.Key}):
			if !apple {
				out = append(out, ch)
			}
		default:
			out = append(out, ch)
		}
	}
	return out
}

func (s shortcut) listed(linux bool) shortcut {
	if linux {
		s.Unlisted = slices.Concat(s.Unlisted, s.LinuxUnlisted)
	}
	return s
}

func (s shortcut) caps(apple bool) [][]string {
	if s.Text != "" {
		return [][]string{{s.Text}}
	}
	var out [][]string
	for _, ch := range s.shown(apple) {
		out = append(out, ch.parts())
	}
	return out
}

func (s shortcut) label(apple bool) string {
	var words []string
	for _, caps := range s.caps(apple) {
		words = append(words, strings.Join(caps, " "))
	}
	return strings.Join(words, " or ")
}

func (a *App) helpKeys(c *ui.Context) {
	if !a.keysOpen && keyHelp.pressed(c) {
		a.keysOpen = true
	}
}

func (a *App) keysSheet(c *ui.Context, k kit.Colors) {
	if !a.keysOpen {
		return
	}
	el := ui.DialogBase(c, &a.keysOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(k.Backdrop)
		w, h := c.Size()
		panel.Width(min(keysWidth, w-2*kit.Space16)).MaxHeight(h-2*kit.Space16).Background(k.BG).
			Border(1, k.Line).Radius(kit.RadiusLG).Shadow(0, 8, 24, 0, k.Shadow).Label("Keyboard shortcuts")
		panel.Children(func() {
			if keyHelpClose.pressed(c) {
				a.keysOpen = false
			}
			ui.Scroll(c).Grow(1).Padding(kit.Space16).Children(func() {
				ui.Column(c).Gap(kit.Space12).Children(func() {
					ui.Text(c, "Keyboard shortcuts").FontSize(kit.Heading.Size).Bold().TextColor(k.FG)
					group := ""
					for _, s := range shortcuts {
						if s.Group != group {
							group = s.Group
							kit.FieldLabel(c, k, group)
						}
						a.shortcutRow(c, k, s)
					}
				})
			})
		})
	})
	if el.Dismissed() {
		a.keysOpen = false
	}
}

const keysWidth = 520

func (a *App) shortcutRow(c *ui.Context, k kit.Colors, s shortcut) {
	s = s.listed(a.Linux)
	ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Label(s.Does + ": " + kit.KeysName(s.label(a.Apple))).Children(func() {
		ui.Row(c).Gap(kit.Space6).AlignItems(ui.Center).Width(keyColumn).Shrink(0).Wrap().Children(func() {
			for i, caps := range s.caps(a.Apple) {
				if i > 0 {
					ui.Text(c, "or").FontSize(kit.Meta.Size).TextColor(k.Muted)
				}
				for _, part := range caps {
					kit.Keycap(c, k, part)
				}
			}
		})
		ui.Text(c, s.Does).FontSize(kit.Body.Size).TextColor(k.FG).Grow(1).MinWidth(0)
	})
}

const keyColumn = 190
