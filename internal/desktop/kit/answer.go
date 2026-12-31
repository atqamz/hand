package kit

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	AnswerHigh   = 40
	answerCorner = 8
	keySquare    = 20
	keyCorner    = 5
)

func keyDigit(c *ui.Context, k Colors, key string) {
	ui.Row(c).Size(keySquare, keySquare).Radius(keyCorner).Background(k.Screen).Shrink(0).
		Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		ui.Text(c, key).FontSize(Meta.Size).Bold().TextColor(k.ScreenFG).SingleLine()
	})
}

func AnswerButton(c *ui.Context, k Colors, key, label string, numbered, busy, disabled bool) ui.Element {
	digit, text := "", label
	if numbered && len(label) > 1 && strings.ContainsRune(". ", rune(label[1])) {
		if rest := strings.TrimLeft(label[1:], ". "); rest != "" {
			digit, text = label[:1], rest
		}
	}
	if busy {
		text, label = "Sending…", "Sending…"
	}
	button := ui.ButtonBase(c.Key(key)).Height(AnswerHigh).MinWidth(AnswerHigh).Padding(0, Space14, 0, Space10).Gap(Space8).
		Radius(answerCorner).Background(k.Answer).Justify(ui.Center).AlignItems(ui.Center).
		Disabled(disabled).Cursor(ui.CursorPointer).Shrink(1)
	if digit != "" {
		button.Label(label)
	}
	button.Children(func() {
		if digit != "" {
			keyDigit(c, k, digit)
		}
		ui.Text(c, text).FontSize(Message.Size).Bold().TextColor(k.FG).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
	return button
}
