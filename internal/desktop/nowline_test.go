package desktop_test

import (
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
)

func TestTheAttemptPageShowsTheWorkAndTheNewestLine(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := attemptPageFixture(t)
		ad := f.attempt[fleetID]
		ad.Task.Title = "Round the cart total the way the invoice does"
		ad.Duration = "42m"
		ad.Doing = &desktop.Doing{
			Text: "Runs go test ./internal/cart after changing the rounding in total.go",
			At:   sceneNow.Add(-40 * time.Second).Format(time.RFC3339),
		}
		f.attempt[fleetID] = ad
		app := newApp(t, f)
		tt := sized(t, app, 1100, 900, dark)
		app.OpenRef("a1")
		tt.Frame()
		mustText(t, tt, "Round the cart total the way the invoice does",
			"claude sonnet low · 42m", "Open task t1",
			"Runs go test ./internal/cart after changing the rounding in total.go",
			"Last sign of work 40 s ago", "Ask s1 about a1")
		title, ok := tt.Find("Round the cart total the way the invoice does")
		if !ok {
			t.Fatal("no work title")
		}
		now, ok := tt.Find("Runs go test ./internal/cart after changing the rounding in total.go")
		if !ok {
			t.Fatal("no newest line")
		}
		if title.Y >= now.Y {
			t.Fatalf("the newest line at %v is not below the title at %v", now, title)
		}
		click(t, tt, "Ask s1 about a1")
		tt.Frame()
		if app.Draft != "About a1: " {
			t.Fatalf("draft = %q", app.Draft)
		}
		if !tt.Focused("Message the supervisor") {
			t.Fatal("Ask did not focus the composer")
		}
	})
}

func TestTheAttemptPageHasNoNowCardWithoutADoingLine(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := attemptPageFixture(t)
		ad := f.attempt[fleetID]
		ad.Task.Title = "Fix the cookie"
		ad.Doing = nil
		f.attempt[fleetID] = ad
		app := newApp(t, f)
		tt := sized(t, app, 1100, 900, dark)
		app.OpenRef("a1")
		tt.Frame()
		mustText(t, tt, "Fix the cookie", "claude sonnet low · 20m")
		mustNotText(t, tt, "Last sign of work")
		mustNotText(t, tt, "Ask s1 about a1")
	})
}
