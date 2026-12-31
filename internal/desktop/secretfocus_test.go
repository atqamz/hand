package desktop_test

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func theCardsPage(f *fixture) { f.decision[fleetID] = f.extra["d1"] }

func pressActingKeys(h *heldWindow) {
	h.t.Helper()
	for _, key := range []ui.Key{ui.KeyK, ui.KeyA, ui.Key1} {
		h.press(key)
	}
	for _, sent := range []string{"akeys:a7:1", "ack:r9"} {
		if h.f.count(sent) != 0 {
			h.t.Errorf("a key sent %s", sent)
		}
	}
}

func TestASecretFieldKeepsTheKeysAtAnotherWidth(t *testing.T) {
	const lines = "made up one\nmade up two\n"
	for _, tc := range []struct {
		name   string
		width  int
		page   string
		pasted string
	}{
		{"wide", 1100, "", ""},
		{"narrow", 400, "", ""},
		{"decision page", 1100, "d1", ""},
		{"several lines pasted", 1100, "", lines},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := secretHolding(t, theCardsPage, decisionNeed("d1"), otherWorker("a7"))
			if tc.width != 1100 {
				h.tt.SetSize(tc.width, 760)
				h.wait()
				h.click("Chat")
				h.wait()
			}
			h.app.Clock = h.clock
			h.app.StartRefresh()
			if tc.page != "" {
				h.app.OpenRef(tc.page)
				h.wait()
			}
			h.click("Value of deploy-key")
			value := madeUpSecret
			if tc.pasted != "" {
				value = tc.pasted
				paste(h.tt, value)
			} else {
				h.tt.Type(value)
			}
			h.put(reportNeed("r9"), decisionNeed("d1"), otherWorker("a7"))
			h.wait()
			h.tt.SetSize(1500-tc.width, 760)
			h.wait()
			pressActingKeys(h)
			h.press(ui.KeyEnter)
			wantValues(t, "save", cardValues(h.f), "d1 "+value)
		})
	}
}

func TestASecretFieldKeepsTheKeysWhileTheBoardIsAway(t *testing.T) {
	for _, tc := range []struct {
		name string
		page string
	}{
		{"ticket", ""},
		{"decision page", "d1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := secretHolding(t, theCardsPage, decisionNeed("d1"), otherWorker("a7"))
			h.app.Clock = h.clock
			h.app.StartRefresh()
			if tc.page != "" {
				h.app.OpenRef(tc.page)
				h.wait()
			}
			h.click("Value of deploy-key")
			h.tt.Type(madeUpSecret)
			h.wait()
			keeps := func(when string) {
				t.Helper()
				h.wait()
				if !h.tt.Focused("Value of deploy-key") {
					t.Fatalf("%s: the field lost the keys", when)
				}
				pressActingKeys(h)
			}
			h.f.fail = errStopped
			h.clock.Advance(time.Minute)
			keeps("after a failed poll")
			h.app.Retry()
			keeps("under the error card")
			h.f.fail = nil
			h.clock.Advance(time.Minute)
			keeps("with the board back")
			h.press(ui.KeyEnter)
			wantValues(t, "save", cardValues(h.f), "d1 "+madeUpSecret)
		})
	}
}

func TestASecretFieldOfThePageKeepsTheKeysAtAnotherWidth(t *testing.T) {
	f := secretsFixture(t)
	app := newApp(t, f)
	tt := sized(t, app, 1100, 760, false)
	app.ShowSecrets(true)
	tt.Frame()
	step(t, tt, "New value for mail-token", "New value of mail-token")
	typeIn(tt, "made up ")
	for _, width := range []int{400, 1100} {
		tt.SetSize(width, 760)
		tt.Frame()
		tt.Frame()
		if !tt.Focused("New value of mail-token") {
			t.Fatalf("at width %d the field lost the keys", width)
		}
	}
	typeIn(tt, "value")
	press(tt, ui.KeyEnter)
	got := changes(f)
	if len(got) != 1 || string(got[0].Value) != "made up value" {
		t.Errorf("%d changes were sent", len(got))
	}
}

func TestARefusedSecretTakesNoFocusFromAFieldBeingWritten(t *testing.T) {
	const message = "Message the supervisor"
	refusal := &desktop.APIError{Status: 400, Code: "bad_request", Message: "made up refusal"}
	for _, tc := range []struct {
		name  string
		given func(*fixture)
		open  func(*heldWindow)
		field string
		other string
		text  func(*desktop.App) string
	}{
		{"card, then the message", func(f *fixture) { f.sec.cardErr = refusal }, func(*heldWindow) {},
			"Value of deploy-key", message, func(a *desktop.App) string { return a.Draft }},
		{"new secret, then its name", func(f *fixture) { f.sec.runErr = refusal }, func(h *heldWindow) {
			h.app.ShowSecrets(true)
			h.wait()
			h.click("Add secret")
		}, "Value of the new secret", "Name", desktop.NewSecretName},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := secretHolding(t, tc.given, decisionNeed("d1"))
			tc.open(h)
			posted := postLater(h.app)
			h.click(tc.field)
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
			refused := waitPost(t, posted)
			h.app.Post = nil
			if tc.other == "Name" {
				for range 60 {
					if h.tt.Focused(tc.other) {
						break
					}
					h.tt.Key(ui.Shift, ui.KeyTab)
					h.wait()
				}
			} else {
				h.click(tc.other)
			}
			h.tt.Type("keep")
			h.wait()
			refused()
			h.wait()
			h.tt.Type("going")
			h.wait()
			if !h.tt.Focused(tc.other) || tc.text(h.app) != "keepgoing" {
				t.Errorf("focused=%t, the field is %d bytes long", h.tt.Focused(tc.other), len(tc.text(h.app)))
			}
		})
	}
}

func TestAnOldFocusRequestMovesNoKeysAtAnotherWidth(t *testing.T) {
	const message, field = "Message the supervisor", "Value of deploy-key"
	start := func(t *testing.T) *heldWindow {
		h := secretHolding(t, theCardsPage, decisionNeed("d1"), otherWorker("a7"))
		h.tt.SetSize(splitWidth, 760)
		h.wait()
		h.app.Clock = h.clock
		h.app.StartRefresh()
		h.app.OpenRef("t1")
		h.wait()
		return h
	}
	narrowThenBoard := func(h *heldWindow) {
		h.tt.SetSize(400, 760)
		h.wait()
		h.app.CloseViewer()
		h.wait()
		h.click("Chat")
		h.wait()
	}
	writes := func(t *testing.T, h *heldWindow, into string) {
		t.Helper()
		h.tt.Type(" on")
		h.wait()
		if !h.tt.Focused(into) {
			t.Errorf("%s lost the keys", into)
		}
	}
	t.Run("not out of the secret field", func(t *testing.T) {
		h := start(t)
		h.click(message)
		h.tt.Type("later")
		h.wait()
		narrowThenBoard(h)
		h.click(field)
		h.tt.Type(madeUpSecret)
		h.wait()
		h.tt.SetSize(splitWidth, 760)
		h.wait()
		writes(t, h, field)
		h.press(ui.KeyEnter)
		wantValues(t, "save", cardValues(h.f), "d1 "+madeUpSecret+" on")
		if h.app.Draft != "later" {
			t.Errorf("the message is %d bytes long", len(h.app.Draft))
		}
	})
	t.Run("not into the secret field", func(t *testing.T) {
		h := secretHolding(t, func(f *fixture) {
			f.sec.cardErr = &desktop.APIError{Status: 400, Code: "bad_request", Message: "made up refusal"}
		}, decisionNeed("d1"))
		posted := postLater(h.app)
		h.click(field)
		h.tt.Type(madeUpSecret)
		h.press(ui.KeyEnter)
		refused := waitPost(t, posted)
		h.app.Post = nil
		st := h.f.status[fleetID]
		st.Needs.Items, st.Needs.Waiting = nil, 0
		h.f.status[fleetID] = st
		refused()
		h.wait()
		mustNotText(t, h.tt, "made up refusal")
		h.click(message)
		h.tt.Type("later")
		h.wait()
		for _, width := range []int{400, splitWidth} {
			h.tt.SetSize(width, 760)
			h.wait()
		}
		h.put(decisionNeed("d1"))
		h.app.Reload()
		h.wait()
		writes(t, h, message)
		if h.app.Draft != "later on" {
			t.Errorf("the message is %d bytes long", len(h.app.Draft))
		}
		h.click("Open")
		h.wait()
		mustText(t, h.tt, "made up refusal")
	})
}

func TestANoteKeepsTheKeysWhenItsCardAsksForASecret(t *testing.T) {
	h := secretHolding(t, paired, decisionNeed("d1"), otherWorker("a7"))
	d := h.f.extra["d1"]
	ask := d.Secret
	set := func(secret *desktop.SecretAsk) {
		h.f.mu.Lock()
		defer h.f.mu.Unlock()
		d.Secret = secret
		h.f.extra["d1"], h.f.decision[fleetID] = d, d
	}
	set(nil)
	h.app.Clock = h.clock
	h.app.StartRefresh()
	h.app.OpenRef("d1")
	h.wait()
	h.click("Note")
	h.tt.Type("keep ")
	h.wait()
	set(ask)
	h.clock.Advance(time.Minute)
	h.wait()
	mustText(t, h.tt, "Paired host · give the value in the Hand window there")
	h.tt.Type("going")
	h.wait()
	if !h.tt.Focused("Note") || h.app.AnswerNote != "keep going" {
		t.Errorf("note focused=%t, %q", h.tt.Focused("Note"), h.app.AnswerNote)
	}
}

func TestALatePictureTakesNoKeysFromASecretCard(t *testing.T) {
	for name, page := range map[string]bool{"rail": false, "decision page": true} {
		t.Run(name, func(t *testing.T) {
			f := withDocs(t, secretsFixture(t))
			f.features = []string{"secrets", "events", "links"}
			f.linkTable = map[string]desktop.Link{onePath: link(oneDoc)}
			f.docBytes[onePicture] = stripes(t, 480, 270, color.RGBA{0x40, 0x7a, 0xcc, 255})
			f.docs[onePicture] = desktop.Doc{Path: onePicture, Name: "one.png", Kind: "image", Size: 100, At: at("1")}
			gate := make(chan struct{})
			f.rawHeld, f.rawGate = onePicture, gate
			d := f.decision[fleetID]
			d.Body = oneText + "\n\n[the guide](" + oneWeb + ")\n\n![The cart](" + onePicture + ")"
			d.Decision.Question = d.Decision.Headline + "\n\n" + d.Body
			d.Options, d.Secret = nil, &desktop.SecretAsk{Name: "deploy-key"}
			f.decision[fleetID] = d
			st := f.status[fleetID]
			st.Needs.Items, st.Needs.Waiting = []desktop.Need{decisionNeed(d.Decision.Ref), otherWorker("a7")}, 2
			f.status[fleetID] = st
			app := newApp(t, f)
			clock, posted := newFakeClock(), make(chan func(), 256)
			app.Now, app.Post = clock.Now, func(fn func()) { posted <- fn }
			h := &heldWindow{t: t, f: f, app: app, tt: sized(t, app, 1100, 2400, false), clock: clock}
			if page {
				app.OpenRef(d.Decision.Ref)
			}
			shows := func(label string) {
				t.Helper()
				pumpUntil(t, posted, func() bool {
					h.tt.Frame()
					_, ok := h.tt.Find(label)
					return ok
				})
			}
			shows("Value of deploy-key")
			shows(oneWeb)
			h.wait()
			h.click("Value of deploy-key")
			h.tt.Type(madeUpSecret[:len(madeUpSecret)/2])
			h.tt.Frame()
			if _, ok := h.tt.Find("Picture The cart"); ok {
				t.Fatalf("the picture was not late: %q", h.tt.Texts())
			}
			close(gate)
			shows("Picture The cart")
			h.tt.Type(madeUpSecret[len(madeUpSecret)/2:])
			h.press(ui.KeyK)
			h.press(ui.Key1)
			h.press(ui.KeyEnter)
			pumpUntil(t, posted, func() bool { return len(cardValues(f)) > 0 })
			wantValues(t, "save", cardValues(f), d.Decision.Ref+" "+madeUpSecret)
			if got := h.tt.OpenedURLs(); len(got) != 0 || app.Screen == desktop.DocScreen || app.Screen == desktop.TaskScreen || f.count("akeys:a7:1") != 0 {
				t.Errorf("a key opened %q, screen %v, or answered the worker", strings.Join(got, " "), app.Screen)
			}
		})
	}
}

func TestARefusedNotNowLeavesTheValueFieldEmpty(t *testing.T) {
	h := secretHolding(t, theCardsPage, decisionNeed("d1"), otherWorker("a7"))
	h.app.Clock = h.clock
	h.app.StartRefresh()
	h.click("Value of deploy-key")
	h.f.action = madeUpRefusal
	posted := postLater(h.app)
	h.click("Not now")
	late := []func(){waitPost(t, posted), waitPost(t, posted)}
	h.app.Post = nil
	h.tt.Type("hel")
	h.wait()
	for _, arrive := range late {
		arrive()
	}
	h.wait()
	mustText(t, h.tt, "The action did not go through")
	if h.tt.Focused("Value of deploy-key") {
		t.Fatal("the value field took the keys after Not now was refused")
	}
	h.app.Post = func(func()) {}
	h.tt.Type("lo")
	h.wait()
	if !strings.HasPrefix(h.app.Draft, "lo") {
		t.Errorf("the message box did not take the keys: draft is %q", h.app.Draft)
	}
	h.press(ui.KeyEnter)
	h.wait()
	wantValues(t, "not now refused", cardValues(h.f))
}

func TestASavedCardGivesTheNextSecretFieldTheKeys(t *testing.T) {
	h := secretHolding(t, theCardsPage, decisionNeed("d1"), decisionNeed("d2"), otherWorker("a7"))
	h.app.Clock = h.clock
	h.app.StartRefresh()
	h.click("Value of deploy-key")
	posted := postLater(h.app)
	h.tt.Type(madeUpSecret)
	h.press(ui.KeyEnter)
	saved := waitPost(t, posted)
	h.app.Post = nil
	st := h.f.status[fleetID]
	st.Needs.Items, st.Needs.Waiting = []desktop.Need{decisionNeed("d2"), otherWorker("a7")}, 2
	h.f.status[fleetID] = st
	saved()
	h.wait()
	if !h.tt.Focused("Value of deploy-key") {
		t.Fatal("the next secret field did not take the keys")
	}
}

func TestAChangeOfFleetForgetsTheRememberedSecretField(t *testing.T) {
	h := secretHolding(t, theCardsPage, decisionNeed("d1"), otherWorker("a7"))
	h.app.Clock = h.clock
	h.app.StartRefresh()
	h.click("Value of deploy-key")
	h.tt.Type(madeUpSecret)
	h.wait()
	h.app.SelectFleet(secondID)
	h.wait()
	h.app.SelectFleet(fleetID)
	h.wait()
	h.app.Retry()
	h.wait()
	if h.tt.Focused("Value of deploy-key") {
		t.Error("the value field took the keys after the fleet changed")
	}
}

func TestASavedCardLeavesTheKeysInAnotherViewersField(t *testing.T) {
	h := secretHolding(t, theCardsPage, decisionNeed("d1"), decisionNeed("d2"), otherWorker("a7"))
	d := h.f.extra["d2"]
	d.Secret = nil
	h.f.extra["d2"] = d
	h.click("Value of deploy-key")
	posted := postLater(h.app)
	h.tt.Type(madeUpSecret)
	h.press(ui.KeyEnter)
	saved := waitPost(t, posted)
	h.app.Post = nil
	h.app.OpenRef("d2")
	h.wait()
	h.click("Note")
	h.tt.Type("keep")
	h.wait()
	if h.app.AnswerNote != "keep" {
		t.Fatalf("the note is %q", h.app.AnswerNote)
	}
	saved()
	h.wait()
	h.tt.Type(" going")
	h.wait()
	if h.app.AnswerNote != "keep going" {
		t.Errorf("the answer took the keys from the field being written: %q", h.app.AnswerNote)
	}
}

func TestASavedCardLeavesTheKeysInTheMessageBoxDuringTheHold(t *testing.T) {
	h := secretHolding(t, theCardsPage, decisionNeed("d1"), decisionNeed("d2"), otherWorker("a7"))
	h.app.Clock = h.clock
	h.app.StartRefresh()
	h.click("Value of deploy-key")
	posted := postLater(h.app)
	h.tt.Type(madeUpSecret)
	h.press(ui.KeyEnter)
	saved := waitPost(t, posted)
	h.app.Post = nil
	st := h.f.status[fleetID]
	st.Needs.Items, st.Needs.Waiting = []desktop.Need{decisionNeed("d2"), otherWorker("a7")}, 2
	h.f.status[fleetID] = st
	saved()
	h.tt.Frame()
	h.app.Post = func(func()) {}
	h.click("Message the supervisor")
	h.tt.Type("keep")
	h.tt.Frame()
	h.clock.Advance(2 * time.Second)
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.Focused("Message the supervisor") {
		t.Fatal("the message box lost the keys")
	}
	if h.tt.Focused("Value of deploy-key") {
		t.Fatal("the next secret field took the keys from the message box")
	}
	h.tt.Type("going")
	h.tt.Frame()
	if h.app.Draft != "keepgoing" {
		t.Fatalf("the message box has %q, want %q", h.app.Draft, "keepgoing")
	}
	h.press(ui.KeyEnter)
	h.tt.Frame()
	if got := cardValues(h.f); len(got) != 1 || got[0] != "d1 "+madeUpSecret {
		t.Errorf("Enter sent a card value: %q", got)
	}
}

func TestASavedCardLeavesTheKeysInTheDocumentFindField(t *testing.T) {
	for _, tc := range []struct {
		name, label, first, second, want string
	}{
		{"find", "Find in file", "line", " 2", "line 2"},
		{"line", "Go to line", "1", "2", "12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := secretHolding(t, theCardsPage, decisionNeed("d1"), otherWorker("a7"))
			h.f = withDocs(t, h.f)
			h.app.Clock = h.clock
			h.click("Value of deploy-key")
			posted := postLater(h.app)
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
			saved := waitPost(t, posted)
			h.app.Post = nil
			h.app.OpenDoc("reports/t1/notes.txt")
			h.wait()
			h.click(tc.label)
			h.tt.Type(tc.first)
			h.tt.Frame()
			if !h.tt.Focused(tc.label) {
				t.Fatalf("%s has no focus after the click", tc.label)
			}
			saved()
			h.tt.Frame()
			h.tt.Type(tc.second)
			h.tt.Frame()
			if !h.tt.Focused(tc.label) {
				t.Fatalf("the save took the keys from %s", tc.label)
			}
			if !h.tt.HasText(tc.want) {
				t.Fatalf("%s received %q, want %q in %q", tc.label, tc.first+tc.second, tc.want, h.tt.Texts())
			}
		})
	}
}

func TestTheSecretsPageDrawsNoDirectionCharacter(t *testing.T) {
	f := secretsFixture(t)
	const reason = "Log in \u202enow\u202c to retry"
	f.sec.list.Secrets[1].Note = reason
	f.sec.uses["mail-token"][0].Why = reason
	f.sec.uses["mail-token"][0].Command = reason
	_, tt := secretsPage(t, f)
	step(t, tt, "History of mail-token")
	all := strings.Join(tt.Texts(), "\n")
	if strings.ContainsAny(all, "\u202e\u202c") || strings.Count(all, "U+202E") != 3 {
		t.Errorf("drew %q", tt.Texts())
	}
}
