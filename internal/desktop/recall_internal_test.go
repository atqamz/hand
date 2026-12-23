package desktop

import "testing"

func TestAnotherFleetStartsAtTheTopOfItsBoard(t *testing.T) {
	a := &App{Fleets: []Fleet{{ID: "f1"}, {ID: "f2"}}, Fleet: Fleet{ID: "f1"}, DraftDir: t.TempDir()}
	a.boardScroll.Y = 100
	a.SelectFleet("f2")
	if a.boardScroll.Y != 0 {
		t.Fatalf("the second fleet's board is scrolled to %v", a.boardScroll.Y)
	}
}
