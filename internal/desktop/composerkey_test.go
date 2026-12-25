package desktop_test

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func TestTheComposerKeyFocusesTheMessageBox(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		app := newApp(t, goldenFixture(t))
		tt := sized(t, app, 1100, 760, dark)
		app.Show(desktop.TasksScreen)
		tt.Frame()
		tt.Key(0, ui.KeyM)
		tt.Frame()
		if app.Screen != desktop.BoardScreen {
			t.Fatalf("M left %v", app.Screen)
		}
		if !tt.Focused("Message the supervisor") {
			t.Fatalf("M did not focus the composer: %q", tt.Texts())
		}
		click(t, tt, "Message the supervisor")
		tt.Type("m")
		tt.Type("m")
		tt.Frame()
		if app.Draft != "mm" {
			t.Fatalf("typing m in the composer made draft %q", app.Draft)
		}
		if !tt.Focused("Message the supervisor") {
			t.Fatal("typing m moved the focus")
		}
		found := false
		for _, row := range desktop.ShortcutRows() {
			if row.Does == "Focus the message box" && len(row.Caps) == 1 && slices.Equal(row.Caps[0], []string{"M"}) {
				found = true
			}
		}
		if !found {
			t.Fatal("the shortcut sheet lacks the composer key")
		}
	})
}

func TestMOnADecisionKeyedMPicksTheOptionOnThePageAndRail(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := choiceFixture(t)
		d := f.decision[fleetID]
		d.Options[0].Key, d.Options[0].Value = "M", "M. Yes, keep it"
		d.Options[1].Key, d.Options[1].Value = "N", "N. No, rename it"
		f.decision[fleetID] = d
		app := newApp(t, f)
		tt := sized(t, app, 1100, 760, dark)
		app.OpenRef("d1")
		tt.Frame()
		tt.Key(0, ui.KeyM)
		tt.Frame()
		if app.AnswerChoice != "M. Yes, keep it" {
			t.Fatalf("M on the decision page picked %q", app.AnswerChoice)
		}

		f = choiceFixture(t)
		d = f.decision[fleetID]
		d.Options[0].Key, d.Options[0].Value = "M", "M. Yes, keep it"
		d.Options[1].Key, d.Options[1].Value = "N", "N. No, rename it"
		f.decision[fleetID] = d
		app = newApp(t, f)
		tt = sized(t, app, 1100, 760, dark)
		click(t, tt, "Keep the old cookie name?")
		tt.Key(0, ui.KeyM)
		tt.Frame()
		if app.AnswerChoice != "M. Yes, keep it" {
			t.Fatalf("M on the rail decision picked %q", app.AnswerChoice)
		}
	})
}

func TestMWithoutAnMDecisionKeyFocusesTheComposer(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		app := newApp(t, choiceFixture(t))
		tt := sized(t, app, 1100, 760, dark)
		app.OpenRef("d1")
		tt.Frame()
		tt.Key(0, ui.KeyM)
		tt.Frame()
		if app.AnswerChoice != "" {
			t.Fatalf("M picked %q", app.AnswerChoice)
		}
		if !tt.Focused("Message the supervisor") {
			t.Fatal("M did not focus the composer on a decision page without an M option")
		}

		app = newApp(t, choiceFixture(t))
		tt = sized(t, app, 1100, 760, dark)
		click(t, tt, "Keep the old cookie name?")
		tt.Key(0, ui.KeyM)
		tt.Frame()
		if app.AnswerChoice != "" {
			t.Fatalf("M on the rail picked %q", app.AnswerChoice)
		}
		if !tt.Focused("Message the supervisor") {
			t.Fatal("M did not focus the composer on a rail decision without an M option")
		}
	})
}

func TestMAndAskExpandTheCollapsedSupervisor(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := attemptPageFixture(t)
		ad := f.attempt[fleetID]
		ad.Doing = &desktop.Doing{
			Text: "Runs go test ./internal/cart after changing the rounding in total.go",
			At:   sceneNow.Add(-40 * time.Second).Format(time.RFC3339),
		}
		f.attempt[fleetID] = ad
		app := newApp(t, f)
		tt := sized(t, app, 1440, 900, dark)
		app.OpenRef("a1")
		tt.Frame()
		click(t, tt, "Collapse the supervisor")
		tt.Frame()
		if tt.Focused("Message the supervisor") {
			t.Fatal("the composer is focused while the supervisor is collapsed")
		}
		tt.Key(0, ui.KeyM)
		tt.Frame()
		if !tt.Focused("Message the supervisor") {
			t.Fatal("M did not focus the composer after the supervisor was collapsed")
		}

		f = attemptPageFixture(t)
		ad = f.attempt[fleetID]
		ad.Doing = &desktop.Doing{
			Text: "Runs go test ./internal/cart after changing the rounding in total.go",
			At:   sceneNow.Add(-40 * time.Second).Format(time.RFC3339),
		}
		f.attempt[fleetID] = ad
		app = newApp(t, f)
		tt = sized(t, app, 1440, 900, dark)
		app.OpenRef("a1")
		tt.Frame()
		click(t, tt, "Collapse the supervisor")
		tt.Frame()
		click(t, tt, "Ask s1 about a1")
		tt.Frame()
		if app.Draft != "About a1: " {
			t.Fatalf("draft = %q", app.Draft)
		}
		if !tt.Focused("Message the supervisor") {
			t.Fatal("Ask did not focus the composer after the supervisor was collapsed")
		}
	})
}
