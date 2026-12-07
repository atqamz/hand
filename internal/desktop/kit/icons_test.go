package kit

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"testing"
)

var iconDefinition = regexp.MustCompile(`\{\{define "icon-([a-z]+)"\}\}(<svg .*?</svg>)\{\{end\}\}`)
var glyphDown = regexp.MustCompile(`down: \["([^"]+)", "([^"]+)"\]`)
var iconDecoration = regexp.MustCompile(` (class|aria-hidden)="[^"]*"`)

var iconNames = []string{
	"attach", "back", "board", "chat", "chevron", "close", "down", "failure", "fleets", "gear", "idle",
	"interrupt", "mark", "menu", "more", "passing", "phone", "plus", "running", "screen", "search", "sidebar", "tasks", "waiting",
}

func TestIconNames(t *testing.T) {
	if got := slices.Sorted(maps.Keys(sources)); !slices.Equal(got, iconNames) {
		t.Errorf("icons = %v, want %v", got, iconNames)
	}
}

func TestIconsMatchBoard(t *testing.T) {
	b, err := os.ReadFile("../../board/templates/icons.html")
	if err != nil {
		t.Fatal(err)
	}
	board := map[string]string{}
	for _, m := range iconDefinition.FindAllStringSubmatch(string(b), -1) {
		board[m[1]] = iconDecoration.ReplaceAllString(m[2], "")
	}
	app, err := os.ReadFile("../../board/static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if m := glyphDown.FindStringSubmatch(string(app)); m != nil {
		board["down"] = svg("", `<path d="`+m[1]+`"/><path d="`+m[2]+`"/>`)
	}
	for name, src := range sources {
		if name == "gear" || name == "phone" || name == "chat" {
			continue
		}
		want, ok := board[name]
		if !ok {
			t.Errorf("icon %q is not in icons.html or app.js", name)
			continue
		}
		if src != want {
			t.Errorf("icon %q drifts from icons.html\n kit:   %s\n board: %s", name, src, want)
		}
	}
}
