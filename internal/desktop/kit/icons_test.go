package kit

import (
	"maps"
	"slices"
	"testing"
)

var iconNames = []string{
	"attach", "back", "board", "chat", "chevron", "close", "down", "failure", "fleets", "gear", "idle",
	"interrupt", "mark", "menu", "more", "passing", "phone", "plus", "running", "screen", "search", "sidebar", "tasks", "waiting",
}

func TestIconNames(t *testing.T) {
	if got := slices.Sorted(maps.Keys(sources)); !slices.Equal(got, iconNames) {
		t.Errorf("icons = %v, want %v", got, iconNames)
	}
}
