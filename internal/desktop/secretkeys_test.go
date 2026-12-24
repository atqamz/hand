package desktop_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/secret"
)

func secretHolding(t *testing.T, given func(*fixture), items ...desktop.Need) *heldWindow {
	t.Helper()
	f := secretsFixture(t)
	st := f.status[fleetID]
	st.Needs.Items, st.Needs.Waiting = items, len(items)
	f.status[fleetID] = st
	d := f.decision[fleetID]
	f.extra = map[string]desktop.DecisionDetail{}
	for _, ref := range []string{"d1", "d2"} {
		d.Decision.Ref, d.Decision.Headline, d.Decision.Question = ref, "Keep the name "+ref+"?", "Keep the name "+ref+"?"
		d.Secret = &desktop.SecretAsk{Name: "deploy-key"}
		f.extra[ref] = d
	}
	if given != nil {
		given(f)
	}
	app := newApp(t, f)
	clock := newFakeClock()
	app.Now = clock.Now
	h := &heldWindow{t: t, f: f, app: app, tt: sized(t, app, 1100, 760, false), clock: clock}
	h.wait()
	return h
}

func paired(f *fixture) {
	for i := range f.fleets {
		f.fleets[i].Host = rtHostA
	}
}

func postLater(app *desktop.App) chan func() {
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	return posted
}

func TestDigitKeysPickNothingOnASecretCard(t *testing.T) {
	for _, c := range []struct {
		name  string
		given func(*fixture)
		want  string
	}{
		{"host", func(*fixture) {}, ""},
		{"paired", paired, "1. Yes, keep it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := secretsFixture(t)
			c.given(f)
			app, tt := secretCardPage(t, f)
			press(tt, ui.Key1)
			press(tt, ui.KeyEnter)
			if f.choice != c.want {
				t.Errorf("1 and Enter answered %q, want %q", f.choice, c.want)
			}
			if c.want == "" && app.AnswerChoice != "" {
				t.Errorf("1 picked %q", app.AnswerChoice)
			}
		})
	}
}

func TestASecretCardIsSavedOnce(t *testing.T) {
	f := secretsFixture(t)
	app, tt := secretCardPage(t, f)
	posted := postLater(app)
	step(t, tt, "Value of deploy-key")
	typeIn(tt, madeUpSecret)
	press(tt, ui.KeyEnter)
	saved := waitPost(t, posted)
	app.Post = nil
	step(t, tt, "Saving…")
	press(tt, ui.KeyEnter)
	desktop.SaveSecretCard(app, "d1")
	saved()
	wantValues(t, "save", cardValues(f), "d1 "+madeUpSecret)
}

func TestALateCardAnswerStaysWithItsFleet(t *testing.T) {
	f := secretsFixture(t)
	app, tt := secretCardPage(t, f)
	posted := postLater(app)
	step(t, tt, "Value of deploy-key")
	typeIn(tt, madeUpSecret)
	press(tt, ui.KeyEnter)
	saved := waitPost(t, posted)
	app.Post = nil
	app.SelectFleet(secondID)
	tt.Frame()
	saved()
	tt.Frame()
	mustNotText(t, tt, "d1 answered")
}

func TestASecretValueLeavesAtOnce(t *testing.T) {
	for _, c := range []struct {
		name  string
		open  []string
		field string
		leave func(*fixture, *desktop.App)
	}{
		{"another fleet", []string{"Set value for deploy-key"}, "New value of deploy-key", func(_ *fixture, app *desktop.App) {
			app.SelectFleet(secondID)
		}},
		{"removed meanwhile", []string{"New value for mail-token"}, "New value of mail-token", func(f *fixture, app *desktop.App) {
			f.mu.Lock()
			f.sec.list.Secrets = f.sec.list.Secrets[:1]
			f.mu.Unlock()
			desktop.LoadSecrets(app)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := secretsFixture(t)
			app, tt := secretsPage(t, f)
			step(t, tt, c.open...)
			step(t, tt, c.field)
			typeIn(tt, madeUpSecret)
			if !desktop.SecretHeld(app) {
				t.Fatal("the field took no value")
			}
			c.leave(f, app)
			if desktop.SecretHeld(app) {
				t.Error("the value is still held")
			}
		})
	}
}

func TestNoKeyActsWhileASecretIsHeld(t *testing.T) {
	lines := func(h *heldWindow) { paste(h.tt, "made up one\nmade up two\n") }
	for _, c := range []struct {
		name  string
		other desktop.Need
		fill  func(*heldWindow)
		key   ui.Key
		acted string
	}{
		{"a report after several lines", reportNeed("r1"), lines, ui.KeyA, "ack:r1"},
		{"a worker after several lines", otherWorker("a7"), lines, ui.Key1, "akeys:a7:1"},
		{"a worker while it is sent", otherWorker("a7"), func(h *heldWindow) {
			postLater(h.app)
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
		}, ui.Key1, "akeys:a7:1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := secretHolding(t, nil, decisionNeed("d1"), c.other)
			h.click("Value of deploy-key")
			c.fill(h)
			for _, key := range []ui.Key{ui.KeyK, c.key} {
				h.press(key)
				h.clock.Advance(150 * time.Millisecond)
				h.tt.Frame()
			}
			if n := h.f.count(c.acted); n != 0 {
				t.Errorf("k and a key acted %d times: %s", n, c.acted)
			}
		})
	}
	t.Run("help while a new value is sent", func(t *testing.T) {
		f := secretsFixture(t)
		app, tt := secretsPage(t, f)
		step(t, tt, "New value for mail-token", "New value of mail-token")
		postLater(app)
		typeIn(tt, madeUpSecret)
		press(tt, ui.KeyEnter)
		tt.Key(ui.Shift, ui.KeySlash)
		tt.Frame()
		mustNotText(t, tt, "Show this list")
	})
}

func onItsPage(h *heldWindow) {
	h.t.Helper()
	openDecisionPage(h.app, h.tt)
	h.click("Value of deploy-key")
	h.tt.Type(madeUpSecret)
	h.tt.Frame()
}

func TestASecretValueLeavesWithItsTicket(t *testing.T) {
	for _, c := range []struct {
		name string
		away func(*heldWindow)
	}{
		{"another ticket and back", func(h *heldWindow) {
			h.click("Cookie fixed r1")
			h.click("Keep the name d1?")
		}},
		{"the ticket replaced", func(h *heldWindow) {
			h.put(decisionNeed("d2"), reportNeed("r1"))
			h.wait()
			h.tt.Type("made-up-after")
			h.tt.Frame()
			if desktop.SecretHeld(h.app) || h.app.AnswerNote != "" {
				h.t.Errorf("letters went into the next ticket")
			}
			h.put(decisionNeed("d1"), reportNeed("r1"))
			h.wait()
			h.click("Keep the name d1?")
		}},
		{"its page closed", func(h *heldWindow) {
			onItsPage(h)
			h.app.CloseViewer()
			h.wait()
		}},
		{"back from its page", func(h *heldWindow) {
			onItsPage(h)
			h.app.Back()
			h.wait()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := secretHolding(t, nil, decisionNeed("d1"), reportNeed("r1"))
			h.click("Value of deploy-key")
			h.tt.Type(madeUpSecret)
			h.tt.Frame()
			if h.app.AnswerNote != "" {
				t.Fatal("the value went into the note")
			}
			c.away(h)
			h.click("Value of deploy-key")
			h.tt.Key(ui.Cmd, ui.KeyZ)
			h.tt.Frame()
			h.click("Save value")
			wantValues(t, "save", cardValues(h.f), "d1 ")
		})
	}
}

func TestARefusalDoesNotFocusASecretCardLaterOn(t *testing.T) {
	f := secretsFixture(t)
	f.sec.cardErr = &desktop.APIError{Status: 400, Code: "bad_request", Message: "made up refusal"}
	h := secretHolding(t, func(g *fixture) { g.sec.cardErr = f.sec.cardErr }, decisionNeed("d1"))
	posted := postLater(h.app)
	h.click("Value of deploy-key")
	h.tt.Type(madeUpSecret)
	h.press(ui.KeyEnter)
	refused := waitPost(t, posted)
	h.app.Post = nil
	refused()
	h.app.Show(desktop.TasksScreen)
	h.wait()
	h.app.Show(desktop.BoardScreen)
	h.wait()
	mustText(t, h.tt, "made up refusal")
	if h.tt.Focused("Value of deploy-key") {
		t.Error("the field took the focus long after the refusal")
	}
}

func TestOnlyAPairedCardSaysWhereToGiveTheValue(t *testing.T) {
	how := func(f *fixture) {
		d := f.extra["d1"]
		d.Decision.Question += "\n\n" + secret.CardHow("deploy-key")
		d.Body = d.Decision.Question
		f.extra["d1"] = d
	}
	said := func(tt *ui.Tester) bool {
		return strings.Contains(strings.Join(tt.Texts(), "\n"), "Give the value in the Hand window on the host")
	}
	for _, c := range []struct {
		name string
		host bool
	}{{"host", true}, {"paired", false}} {
		t.Run(c.name, func(t *testing.T) {
			h := secretHolding(t, func(f *fixture) {
				how(f)
				if !c.host {
					paired(f)
				}
			}, decisionNeed("d1"))
			if said(h.tt) == c.host {
				t.Errorf("on the Board the sentence is shown: %t", said(h.tt))
			}
			openDecisionPage(h.app, h.tt)
			if said(h.tt) == c.host {
				t.Errorf("on the decision page the sentence is shown: %t", said(h.tt))
			}
		})
	}
}

func TestAPermissionIsSentOnce(t *testing.T) {
	f := secretsFixture(t)
	_, tt := secretsPage(t, f)
	f.mu.Lock()
	f.sec.runErr, f.sec.listErr = &desktop.AppliedUnread{}, errors.New("made up: no route to the board")
	f.mu.Unlock()
	step(t, tt, "Permission of deploy-key", "always")
	for range 5 {
		tt.Frame()
	}
	if n := len(changes(f)); n != 1 {
		t.Errorf("one permission was sent %d times", n)
	}
}
