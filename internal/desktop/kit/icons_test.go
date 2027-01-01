package kit

import (
	"maps"
	"slices"
	"strconv"
	"testing"
)

func TestIconNames(t *testing.T) {
	want := []string{}
	for _, sign := range []string{SignBlocked, SignFailed, SignDecision, SignReport, SignWorking, SignDone, SignIdle, SignNosup, SignWait} {
		for _, size := range []int{16, 20, 28} {
			want = append(want, sign+"-"+strconv.Itoa(size))
		}
	}
	for _, page := range []string{"bell", "chat", "key", "list", "person", "phone", "skills", "tasks"} {
		want = append(want, page+"-20")
	}
	for _, control := range []string{"attach", "back", "check", "chevron", "close", "down", "fleets", "fold", "gear", "lock", "mark", "menu", "more", "note", "open", "play", "plus", "power", "search", "send", "sidebar", "stop", "unfold", "zoom"} {
		want = append(want, control+"-16")
	}
	for _, key := range []string{"command", "ctrl", "down", "enter", "esc", "left", "right", "shift", "space", "up"} {
		want = append(want, "key-"+key+"-16")
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(icons)); !slices.Equal(got, want) {
		t.Errorf("icons = %v, want %v", got, want)
	}
}
