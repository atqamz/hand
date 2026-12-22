package desktop_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
)

func waitingFour(f *fixture) {
	st := f.status[fleetID]
	st.Needs = desktop.Needs{
		Waiting: 4, Worst: "decision", WorstWord: "waiting",
		Items: []desktop.Need{{Kind: "decision", Ref: "d1"}},
	}
	f.status[fleetID] = st
}

func TestTheLastFleetLeavingClearsThePageBackStackAndHeaderCount(t *testing.T) {
	f := goldenFixture(t)
	waitingFour(f)
	f.fleetsAll = append([]desktop.Fleet(nil), f.fleets...)
	app := newApp(t, f)
	tt := newTesterAt(app, 1400, 900)
	app.OpenRef("t1")
	tt.Frame()
	app.OpenRef("a1")
	tt.Frame()
	if app.Screen != desktop.AttemptScreen || app.Ref != "a1" {
		t.Fatalf("opened %v %q, want the attempt a1", app.Screen, app.Ref)
	}
	app.OpenBoardLink("no-such-page")
	tt.Frame()
	mustText(t, tt, "This page did not open")
	setFleets(f, 0)
	app.Refresh()
	tt.Frame()
	if app.Fleet.ID != "" {
		t.Fatalf("fleet = %q after the last fleet left", app.Fleet.ID)
	}
	mustNotText(t, tt, "This page did not open")
	if app.Screen != desktop.BoardScreen || app.Ref != "" {
		t.Fatalf("the departed fleet's page stayed: %v %q", app.Screen, app.Ref)
	}
	mustText(t, tt, "No fleet on this computer yet.")
	if _, ok := tt.Find("Board, 4 waiting"); ok {
		t.Fatal("the header kept the departed fleet's waiting count")
	}
	app.Back()
	tt.Frame()
	if app.Screen != desktop.BoardScreen || app.Ref != "" {
		t.Fatalf("Back after the last fleet left restored %v %q", app.Screen, app.Ref)
	}
}

func TestTheLastFleetLeavingDropsTheAppLink(t *testing.T) {
	f := goldenFixture(t)
	f.fleetsAll = append([]desktop.Fleet(nil), f.fleets...)
	app, tt := phoneTester(t, newPhoneModel(f), false)
	mint(t, tt)
	if !desktop.PhoneHeld(app) {
		t.Fatal("no link held after minting")
	}
	setFleets(f, 0)
	app.Refresh()
	tt.Frame()
	if desktop.PhoneHeld(app) {
		t.Fatal("the link is still held after the last fleet left")
	}
}

func TestTheLastFleetLeavingClearsTheBadge(t *testing.T) {
	f := quietPair(t)
	f.fleetsAll = append([]desktop.Fleet(nil), f.fleets...)
	setNeeds(f, fleetID, decisions(2))
	app, clock, s := osApp(t, f)
	tickFor(clock, 3*time.Second)
	setFleets(f, 0)
	app.Refresh()
	tickFor(clock, 30*time.Second)
	if want := []int{2, 0}; !slices.Equal(s.badge, want) {
		t.Fatalf("badge pushes %v, want %v", s.badge, want)
	}
	if got := app.Title(); got != "Hand" {
		t.Fatalf("title = %q with no fleet, want Hand", got)
	}
}

func TestTheOfflineInstallClearsTheDepartedFleet(t *testing.T) {
	f := goldenFixture(t)
	waitingFour(f)
	app := newApp(t, f)
	tt := newTesterAt(app, 1400, 900)
	app.OpenRef("t1")
	tt.Frame()
	app.OpenRef("a1")
	tt.Frame()
	app.Start = func(context.Context, string) (string, error) { return "", nil }
	f.fail = errors.New("dial tcp 127.0.0.1:7777: connect: connection refused")
	app.Refresh()
	tt.Frame()
	if app.Fleet.ID != "" {
		t.Fatalf("fleet = %q on an offline install", app.Fleet.ID)
	}
	if app.Screen != desktop.BoardScreen || app.Ref != "" {
		t.Fatalf("the departed fleet's page stayed: %v %q", app.Screen, app.Ref)
	}
	if got := app.Status.Needs.Waiting; got != 0 {
		t.Fatalf("the departed fleet's status stayed: %d waiting", got)
	}
	if _, ok := tt.Find("Board, 4 waiting"); ok {
		t.Fatal("the header kept the departed fleet's waiting count")
	}
	app.Back()
	tt.Frame()
	if app.Screen != desktop.BoardScreen || app.Ref != "" {
		t.Fatalf("Back after an offline install restored %v %q", app.Screen, app.Ref)
	}
}
