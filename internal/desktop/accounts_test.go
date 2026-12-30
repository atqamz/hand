package desktop_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

type accountFake struct {
	data    desktop.Accounts
	readErr error
	runErr  error
	log     []desktop.AccountChange
}

func (f *fixture) Accounts(ctx context.Context, id string) (desktop.Accounts, error) {
	f.note("accounts")
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.acc.data
	out.Accounts = slices.Clone(out.Accounts)
	return out, f.acc.readErr
}

func (f *fixture) AccountsRun(ctx context.Context, id string, ch desktop.AccountChange) (desktop.Accounts, error) {
	f.note("accounts:run")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acc.log = append(f.acc.log, ch)
	if f.acc.runErr != nil {
		return desktop.Accounts{}, f.acc.runErr
	}
	f.acc.data.Accounts = slices.Clone(f.acc.data.Accounts)
	if ch.Spare {
		f.acc.data.Spare = ch.Account
	} else {
		i := slices.IndexFunc(f.acc.data.Accounts, func(a desktop.Account) bool { return a.Name == ch.Account })
		f.acc.data.Accounts[i].Daily = ch.Daily
	}
	out := f.acc.data
	out.Receipt = "made up receipt"
	return out, nil
}

func (f *fixture) accountChanges() []desktop.AccountChange {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.acc.log)
}

func accountsFixture(t *testing.T) *fixture {
	t.Helper()
	f := goldenFixture(t)
	f.features = []string{"accounts"}
	f.acc.data = desktop.Accounts{Own: "studio", Accounts: []desktop.Account{
		{Harness: "claude", Name: "default"},
		{Harness: "claude", Name: "side", Daily: 12.5},
		{Harness: "claude", Name: "studio", Daily: 20},
		{Harness: "claude", Name: "gone", Daily: 5, Unlisted: true},
	}}
	for id, st := range f.status {
		st.Shares = []desktop.Share{
			{Harness: "claude", Account: "side"},
			{Harness: "claude", Account: "studio", Known: true, Held: true, Used: 61, Open: 60, Opens: "2026-11-02T00:00:00Z", Stopped: []string{"a12"}},
		}
		f.status[id] = st
	}
	return f
}

func accountsPage(t *testing.T, f *fixture, dark bool) (*desktop.App, *ui.Tester) {
	t.Helper()
	app := newApp(t, f)
	tt := darkTester(app, dark)
	app.Show(desktop.SkillsScreen)
	tt.Frame()
	step(t, tt, "Accounts")
	return app, tt
}

func wantAccountChanges(t *testing.T, f *fixture, want ...desktop.AccountChange) {
	t.Helper()
	if got := f.accountChanges(); !slices.Equal(got, want) {
		t.Fatalf("sent %+v, want %+v", got, want)
	}
}

func replaceText(t *testing.T, tt *ui.Tester, field, text string) {
	t.Helper()
	step(t, tt, field)
	tt.Key(ui.Cmd, ui.KeyA)
	typeIn(tt, text)
}

const (
	studioField = "Percent per workday of claude (studio)"
	studioSave  = "Save the share of claude (studio)"
	spareOff    = "Spare account of this fleet: Off"
	spareWarns  = "While claude (studio) is held at its share, the text of this fleet's work then also goes to the subscription of claude (side)."
)

func TestTheAccountsPageSetsAShare(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := accountsFixture(t)
		_, tt := accountsPage(t, f, dark)
		mustText(t, tt, "this fleet's own account", "No share", "Opens 12.5% each workday · no reading yet, not held",
			"Opens 20% each workday · held, 61% of the week used, 60% open. Opens Nov 2, 00:00 (in 12h)",
			"Opens 5% each workday · not in accounts.json, so it holds nothing")
		if _, ok := tt.Find("Save the share of claude (gone)"); ok {
			t.Error("an unlisted account takes a new share")
		}
		replaceText(t, tt, studioField, "x")
		step(t, tt, studioSave)
		mustText(t, tt, "Enter a number above 0 and at most 100.")
		wantAccountChanges(t, f)
		if !tt.Focused(studioField) {
			t.Error("a refused number does not get the focus back")
		}
		replaceText(t, tt, studioField, " 25.5% ")
		press(tt, ui.KeyEnter)
		want := []desktop.AccountChange{{Harness: "claude", Account: "studio", Daily: 25.5}}
		wantAccountChanges(t, f, want...)
		mustText(t, tt, "made up receipt")
		mustNotText(t, tt, "Enter a number above 0 and at most 100.")
		step(t, tt, "Turn off the share of claude (studio)")
		want = append(want, desktop.AccountChange{Harness: "claude", Account: "studio", Off: true})
		wantAccountChanges(t, f, want...)
		if _, ok := tt.Find("Turn off the share of claude (studio)"); ok || !tt.Focused(studioField) {
			t.Error("a share that is off can be turned off, or the focus is lost")
		}
		f.mu.Lock()
		f.acc.runErr = &desktop.APIError{Status: 400, Code: "bad_request", Message: "the share of a workday is a number above 0 and at most 100"}
		f.mu.Unlock()
		replaceText(t, tt, studioField, "200")
		step(t, tt, studioSave)
		mustText(t, tt, "the share of a workday is a number above 0 and at most 100")
		wantAccountChanges(t, f, append(want, desktop.AccountChange{Harness: "claude", Account: "studio", Daily: 200})...)
	})
}

func TestTheSpareIsTurnedOnOnlyAfterItsWarning(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := accountsFixture(t)
		_, tt := accountsPage(t, f, dark)
		before := map[string]int{}
		for _, name := range []string{"claude (studio)", "claude (gone)", "claude (side)"} {
			before[name] = countText(t, tt, name)
		}
		step(t, tt, spareOff)
		for name, n := range before {
			if offered := countText(t, tt, name) > n; offered != (name == "claude (side)") {
				t.Errorf("%s is offered as the spare: %t", name, offered)
			}
		}
		press(tt, ui.KeyEscape)
		mustNotText(t, tt, spareWarns)
		pick := func(from, to string) {
			t.Helper()
			step(t, tt, from)
			press(tt, ui.KeyHome)
			for range map[string]int{"Off": 0, "claude (default)": 1, "claude (side)": 2}[to] {
				press(tt, ui.KeyDown)
			}
			press(tt, ui.KeyEnter)
		}
		pick(spareOff, "claude (side)")
		mustText(t, tt, spareWarns)
		if !slices.ContainsFunc(tt.Announcements(), func(s string) bool { return strings.Contains(s, spareWarns) }) {
			t.Errorf("the warning is not announced: %q", tt.Announcements())
		}
		wantAccountChanges(t, f)
		step(t, tt, "Cancel")
		mustNotText(t, tt, spareWarns)
		if _, ok := tt.Find(spareOff); !ok || !tt.Focused(spareOff) {
			t.Error("Cancel does not go back to Off with the focus on the choice")
		}
		wantAccountChanges(t, f)
		pick(spareOff, "claude (side)")
		press(tt, ui.KeyTab)
		if !tt.Focused("Turn on") {
			t.Fatal("one Tab after the choice is not on Turn on")
		}
		press(tt, ui.KeyEnter)
		want := []desktop.AccountChange{{Spare: true, Harness: "claude", Account: "side"}}
		wantAccountChanges(t, f, want...)
		mustNotText(t, tt, spareWarns)
		pick("Spare account of this fleet: claude (side)", "Off")
		want = append(want, desktop.AccountChange{Spare: true, Harness: "claude"})
		wantAccountChanges(t, f, want...)
		if _, ok := tt.Find(spareOff); !ok {
			t.Error("the choice does not show Off")
		}
	})
}

func TestTurningTheSpareOffShowsWhatHolds(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		const on = "Spare account of this fleet: claude (side)"
		for _, c := range []struct {
			name  string
			err   error
			shows string
			text  string
		}{
			{"refused", madeUpRefusal, on, "made up refusal"},
			{"answer unread", &desktop.AppliedUnread{}, spareOff, "The board took the change but its answer could not be read"},
		} {
			t.Run(c.name, func(t *testing.T) {
				f := accountsFixture(t)
				f.acc.data.Spare, f.acc.runErr = "side", c.err
				_, tt := accountsPage(t, f, dark)
				if c.shows == spareOff {
					f.mu.Lock()
					f.acc.data.Spare = ""
					f.mu.Unlock()
				}
				step(t, tt, on)
				press(tt, ui.KeyHome)
				press(tt, ui.KeyEnter)
				tt.Frame()
				tt.Frame()
				wantAccountChanges(t, f, desktop.AccountChange{Spare: true, Harness: "claude"})
				mustText(t, tt, c.text)
				if _, ok := tt.Find(c.shows); !ok {
					t.Errorf("no %q in %q", c.shows, tt.Texts())
				}
			})
		}
	})
}

func TestTheAccountsPageStates(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		const fault = "budget.json: claude side wants a number above 0 and at most 100"
		paired := func(f *fixture) {
			for i := range f.fleets {
				f.fleets[i].Host = rtHostA
			}
			f.acc.data.Spare = "side"
		}
		for _, c := range []struct {
			name  string
			given func(*fixture)
			want  []string
			gone  []string
		}{
			{"fault", func(f *fixture) {
				f.acc.data.Problem = fault
				f.acc.data.Accounts = []desktop.Account{{Harness: "claude", Name: "default"}, {Harness: "claude", Name: "side"}}
			}, []string{"A file has a fault", fault, "Share not known"}, []string{"No share"}},
			{"paired", paired, []string{"Paired host · change shares and the spare account in the Hand window there", "claude (studio)", "claude (side)"},
				[]string{studioSave, studioField, "Turn off the share of claude (studio)", "Spare account of this fleet: claude (side)"}},
			{"old board", func(f *fixture) { f.features = []string{"skills"} }, []string{"This host has no accounts page", "this board has no accounts endpoints; update hand and restart the board"}, []string{studioSave}},
			{"board away", func(f *fixture) { f.acc.readErr = errors.New("made up: no route to the board") }, []string{"The accounts could not be read", "Retry"}, []string{studioSave}},
			{"one account", func(f *fixture) {
				f.acc.data = desktop.Accounts{Own: "default", Accounts: []desktop.Account{{Harness: "claude", Name: "default"}}}
			}, []string{"claude (default)", "Off. Hand knows no other claude account; name one in accounts.json first."}, []string{spareOff}},
			{"windows note", func(f *fixture) { f.acc.data.Note = "made up note" }, []string{"made up note"}, nil},
		} {
			t.Run(c.name, func(t *testing.T) {
				f := accountsFixture(t)
				c.given(f)
				_, tt := accountsPage(t, f, dark)
				mustText(t, tt, c.want...)
				for _, gone := range c.gone {
					if _, ok := tt.Find(gone); ok {
						t.Errorf("shows %q", gone)
					}
				}
				if c.name == "fault" {
					step(t, tt, "Save the share of claude (side)")
					wantAccountChanges(t, f)
				}
			})
		}
	})
}

func TestASaveWithoutAnAnswerIsNotCalledUnchanged(t *testing.T) {
	lost := errors.New("made up: the connection closed")
	for _, c := range []struct {
		name  string
		open  []string
		err   error
		title string
	}{
		{"share, refused", []string{studioSave}, madeUpRefusal, "The share of claude (studio) was not changed"},
		{"share, no answer", []string{studioSave}, lost, "The share of claude (studio) may not have been changed"},
		{"spare, refused", []string{"Spare account of this fleet: claude (side)"}, madeUpRefusal, "The spare account was not changed"},
		{"spare, no answer", []string{"Spare account of this fleet: claude (side)"}, lost, "The spare account may not have been changed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			themes(t, func(t *testing.T, dark bool, _ string) {
				f := accountsFixture(t)
				f.acc.data.Spare, f.acc.runErr = "side", c.err
				app, tt := accountsPage(t, f, dark)
				posted := postLater(app)
				step(t, tt, c.open...)
				if c.open[0] != studioSave {
					press(tt, ui.KeyHome)
					press(tt, ui.KeyEnter)
				}
				answered := waitPost(t, posted)
				app.Post = nil
				app.Show(desktop.TasksScreen)
				tt.Frame()
				answered()
				tt.Frame()
				if !slices.Contains(tt.Texts(), c.title) {
					t.Errorf("no notice %q in %q", c.title, tt.Texts())
				}
				how := slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.HasSuffix(s, ". Check Accounts for what is set now.") })
				if how != (c.err == lost) {
					t.Errorf("says where to look: %t in %q", how, tt.Texts())
				}
			})
		})
	}
}

func TestAPollKeepsWhatIsTypedOnTheAccountsPage(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := accountsFixture(t)
		app, tt := accountsPage(t, f, dark)
		clock := newFakeClock()
		app.Clock = clock
		app.StartRefresh()
		replaceText(t, tt, studioField, "33")
		f.mu.Lock()
		f.acc.data.Accounts = slices.Clone(f.acc.data.Accounts)
		f.acc.data.Accounts[1].Daily, f.acc.data.Accounts[2].Daily = 40, 41
		f.mu.Unlock()
		for range 6 {
			clock.Advance(desktop.FocusedRefresh)
		}
		tt.Frame()
		mustText(t, tt, "Opens 40% each workday · no reading yet, not held", "Opens 41% each workday · held, 61% of the week used, 60% open. Opens Nov 2, 00:00 (in 12h)")
		step(t, tt, studioSave, "Save the share of claude (side)")
		wantAccountChanges(t, f, desktop.AccountChange{Harness: "claude", Account: "studio", Daily: 33}, desktop.AccountChange{Harness: "claude", Account: "side", Daily: 40})
	})
}

func TestHTTPClientSendsAShareAndTheSpare(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/proof"):
			mac := hmac.New(sha256.New, []byte(testToken))
			mac.Write([]byte(r.URL.Query().Get("nonce")))
			io.WriteString(w, hex.EncodeToString(mac.Sum(nil)))
			return
		case strings.HasSuffix(r.URL.Path, "/session"):
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`"},"data":{"csrf":"made-up-csrf"}}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/"+fleetID+"/api/v1")+" "+string(body))
		io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`"},"receipt":"made up receipt","data":{"accounts":[],"own":"default","spare":""}}`)
	}))
	defer srv.Close()
	c := goldenClient(t, srv.URL)
	for _, ch := range []desktop.AccountChange{
		{Harness: "claude", Account: "side", Daily: 12.5},
		{Harness: "claude", Account: "side", Off: true},
		{Spare: true, Harness: "claude", Account: "side"},
		{Spare: true, Harness: "claude"},
	} {
		if got, err := c.AccountsRun(t.Context(), fleetID, ch); err != nil || got.Receipt != "made up receipt" {
			t.Fatalf("%+v = %+v, %v", ch, got, err)
		}
	}
	want := []string{
		`POST /accounts/share {"account":"side","daily":12.5,"harness":"claude"}`,
		`POST /accounts/share {"account":"side","harness":"claude","off":true}`,
		`POST /accounts/spare {"account":"side","harness":"claude"}`,
		`POST /accounts/spare {"account":"","harness":"claude"}`,
	}
	c.Paired = true
	if _, err := c.AccountsRun(t.Context(), fleetID, desktop.AccountChange{Spare: true, Harness: "claude"}); err == nil || !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q; a paired client answered %v", sent, want, err)
	}
}

func TestScenesAccounts(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, s := range []struct {
			name          string
			width, height int
			fault         bool
		}{
			{"223-accounts-1100x760-", windowWidth, windowHeight, false},
			{"224-accounts-narrow-720x700-", 720, 700, false},
			{"225-accounts-fault-860x480-", desktop.MinWindowWidth, desktop.MinWindowHeight, true},
		} {
			t.Run(s.name+theme(dark), func(t *testing.T) {
				f := accountsFixture(t)
				f.acc.data.Accounts = f.acc.data.Accounts[:3]
				if s.fault {
					f.acc.data.Problem = "budget.json: claude side wants a number above 0 and at most 100: delete the entry to set no share"
					for i := range f.acc.data.Accounts {
						f.acc.data.Accounts[i].Daily = 0
					}
				}
				app := newApp(t, f)
				tt := sized(t, app, s.width, s.height, dark)
				app.ShowAccounts()
				tt.Frame()
				if !s.fault {
					step(t, tt, spareOff)
					for _, key := range []ui.Key{ui.KeyHome, ui.KeyDown, ui.KeyDown, ui.KeyEnter} {
						press(tt, key)
					}
					mustText(t, tt, spareWarns)
				}
				shotSized(t, tt, s.name+theme(dark), s.width, s.height)
			})
		}
	}
}
