package kit

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

const keyGlyph = 14

type keySign struct{ icon, name string }

var keySigns = map[string]keySign{
	"Ctrl":  {"key-ctrl", "Ctrl"},
	"Shift": {"key-shift", "Shift"},
	"Enter": {"key-enter", "Enter"},
	"Esc":   {"key-esc", "Esc"},
	"Space": {"key-space", "Space"},
	"↑":     {"key-up", "Up"},
	"↓":     {"key-down", "Down"},
	"←":     {"key-left", "Left"},
	"→":     {"key-right", "Right"},
	"⌘":     {"key-command", "Command"},
}

func KeyName(key string) string {
	if s, ok := keySigns[key]; ok {
		return s.name
	}
	return key
}

func KeysName(keys string) string {
	words := strings.Fields(keys)
	for i, word := range words {
		words[i] = KeyName(word)
	}
	return strings.Join(words, " ")
}

func Keycap(c *ui.Context, k Colors, key string) {
	sign := keySigns[key]
	box := keyBox(c, k, key)
	if sign.name != "" {
		box.Role(ui.RoleImage).Label(sign.name)
	}
}

func keyBox(c *ui.Context, k Colors, key string) ui.Element {
	box := ui.Row(c).Height(Badge).MinWidth(Badge).Padding(0, Space4).Radius(RadiusSM).Background(k.Key).
		Justify(ui.Center).AlignItems(ui.Center).Shrink(0)
	sign := keySigns[key]
	if sign.name != "" {
		box.Tooltip(sign.name)
	}
	box.Children(func() {
		if sign.icon != "" {
			ui.Icon(c, Icon(sign.icon)).Size(keyGlyph, keyGlyph).TextColor(k.Muted)
			return
		}
		ui.Text(c, key).FontSize(Meta.Size).FontWeight(600).TextColor(k.Muted).SingleLine()
	})
	return box
}

func Keys(c *ui.Context, k Colors, keys string) {
	words := strings.Fields(keys)
	if len(words) == 1 {
		Keycap(c, k, words[0])
		return
	}
	ui.Row(c).Gap(Space4).AlignItems(ui.Center).Shrink(0).Role(ui.RoleImage).Label(KeysName(keys)).Children(func() {
		for _, key := range words {
			keyBox(c, k, key)
		}
	})
}
