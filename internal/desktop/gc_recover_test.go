package desktop_test

import (
	"errors"
	"testing"
	"time"
)

func TestOldFilesTicketOffersAnotherTryAfterAListingError(t *testing.T) {
	f := gcFixture(t)
	f.gcErr = errors.New("timed out")
	tt := darkTester(newApp(t, f), false)
	mustText(t, tt, "Try again")
	mustNotText(t, tt, "Delete now")
	mustNotText(t, tt, "List again")
	f.mu.Lock()
	f.gcErr = nil
	f.mu.Unlock()
	click(t, tt, "Try again")
	tt.Frame()
	mustText(t, tt, "Delete 11 files (1300.0 MiB)")
	mustNotText(t, tt, "Try again")
}

func TestOldFilesTicketReadsTheListAgainWhenTheDeleteAnswerIsUnreadable(t *testing.T) {
	f := gcFixture(t)
	f.gcUnread = true
	tt := darkTester(newApp(t, f), false)
	click(t, tt, "Delete 11 files (1300.0 MiB)")
	tt.Frame()
	click(t, tt, "Delete now")
	tt.Frame()
	mustText(t, tt, "The Board took the delete but its answer could not be read; the list is read again.")
	mustNotText(t, tt, "The delete did not go through")
	if f.calls["gc"] != 2 {
		t.Fatalf("lists = %d, want 2", f.calls["gc"])
	}
}

func TestOldFilesTicketLoadsAgainWhenAListingEndsAfterTheFleetChanged(t *testing.T) {
	f := gcFixture(t)
	f.gcGate, f.gcEntered = make(chan struct{}), make(chan struct{}, 4)
	app, posted := asyncApp(t, f)
	tt := newTester(app)
	select {
	case <-f.gcEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("the listing never started")
	}
	app.SelectFleet(secondID)
	tt.Frame()
	close(f.gcGate)
	for idle := time.NewTimer(time.Second); ; {
		select {
		case fn := <-posted:
			fn()
			idle.Reset(300 * time.Millisecond)
			continue
		case <-idle.C:
		}
		break
	}
	app.SelectFleet(fleetID)
	drainSkills(t, tt, posted, "Delete 11 files (1300.0 MiB)")
}
