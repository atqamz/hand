package desktop_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

type loginFake struct {
	data    desktop.Logins
	readErr error
	hold    chan struct{}
	entered chan struct{}
	far     map[string]desktop.Logins
	checks  []string
	plan    desktop.Fill
	fillErr error
	status  string
	fills   []string
	writing chan struct{}
}

func (f *fixture) Logins(ctx context.Context, id string) (desktop.Logins, error) {
	f.note("logins")
	f.mu.Lock()
	data, err, hold, entered := f.li.data, f.li.readErr, f.li.hold, f.li.entered
	f.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if hold != nil {
		<-hold
	}
	return data, err
}

func loginsFixture(t *testing.T) *fixture {
	t.Helper()
	f := accountsFixture(t)
	f.features = []string{"account_logins", "accounts", "accounts_manage"}
	f.li.data = madeUpLogins()
	return f
}

func loginsPage(t *testing.T, f *fixture) (*desktop.App, *ui.Tester) {
	t.Helper()
	app := newApp(t, f)
	tt := sized(t, app, windowWidth, 1500, false)
	app.Show(desktop.AccountsScreen)
	tt.Frame()
	return app, tt
}

const listOfLogins = "Accounts of this computer"

const longLogin = "a-made-up-account-with-a-very-long-name-that-does-not-fit-in-a-narrow-window"

func madeUpLogins() desktop.Logins {
	return desktop.Logins{
		Accounts: []desktop.Login{
			{Harness: "claude", Name: "default", State: "not checked", Uses: []desktop.LoginUse{{Fleet: "harbor"}}},
			{Harness: "claude", Name: "side", Folder: "/made/up/accounts/claude-side", State: "ok", Uses: []desktop.LoginUse{{Fleet: "harbor", Spare: true}}},
			{Harness: "claude", Name: "studio", Folder: "/made/up/accounts/claude-studio", State: "not signed in", Uses: []desktop.LoginUse{{Fleet: "harbor", Project: "garden"}, {Fleet: "orchard"}}},
			{Harness: "codex", Name: "default", State: "not checked"},
			{Harness: "codex", Name: "work", Folder: "/made/up/accounts/codex-work", State: "unknown", Why: "made up: the status command did not end"},
			{Harness: "codex", Name: "old", State: "not checked", Unlisted: true, Uses: []desktop.LoginUse{{Fleet: "orchard"}}},
			{Harness: "codex", Name: "yard", Folder: "/made/up/accounts/codex-yard", State: "no folder"},
		},
		Projects: []string{"garden", "pier"},
		Defaults: []desktop.LoginChoice{{Harness: "claude", Project: "garden", Account: "studio"}, {Harness: "codex", Account: "work"}},
	}
}

func TestTheAccountsPageListsTheSignIns(t *testing.T) {
	for _, c := range []struct {
		name  string
		given func(*fixture)
		want  []string
		gone  []string
	}{
		{"every state", func(*fixture) {}, []string{
			listOfLogins, "not checked", "signed in", "not signed in", "not known",
			"The login Hand uses when no account is chosen. Used by fleet harbor.",
			"The spare account of fleet harbor.",
			"Used by project garden of fleet harbor, fleet orchard.",
			"The login Hand uses when no account is chosen. Not used.", "Not used. There is no folder at /made/up/accounts/codex-yard.",
			"not listed", "Used by fleet orchard. accounts.json does not list it, so new work on it is refused.",
			"Not used. made up: the status command did not end",
		}, nil},
		{"all signed in", func(f *fixture) { f.li.data.Accounts = f.li.data.Accounts[:2] }, []string{"signed in"}, []string{"not signed in"}},
		{"only one without a folder", func(f *fixture) { f.li.data.Accounts = f.li.data.Accounts[6:] }, []string{"not signed in"}, nil},
		{"text from a file", func(f *fixture) {
			f.li.data.Accounts[4].Why = "made\x1b[31m up\u202e"
			f.li.data.Problem = "accounts.json: made up\x07 fault"
		}, []string{"accounts.json: made upU+0007 fault", "Not used. madeU+001B[31m upU+202E"}, []string{"made\x1b[31m up\u202e", "accounts.json: made up\x07 fault"}},
		{"sign-ins away", func(f *fixture) { f.li.readErr = errors.New("made up: no route to the board") },
			[]string{"The sign-ins could not be read: made up: no route to the board", studioSave}, []string{listOfLogins}},
		{"board that cannot add or remove", func(f *fixture) { f.features = []string{"account_logins", "accounts"} },
			[]string{listOfLogins, studioSave}, []string{"Add account", moreStudio}},
		{"board that only signs in", func(f *fixture) { f.features = []string{"account_logins", "account_sign_in", "accounts"} },
			[]string{"Sign in", "signed in"}, []string{"Add account", moreStudio}},
		{"board without sign-ins", func(f *fixture) { f.features = []string{"accounts"} },
			[]string{"The sign-ins could not be read: this board does not list the sign-ins; update hand and restart the board", studioSave}, []string{listOfLogins}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := loginsFixture(t)
			c.given(f)
			_, tt := loginsPage(t, f)
			mustText(t, tt, c.want...)
			for _, gone := range c.gone {
				if _, found := tt.Find(gone); found || tt.HasText(gone) {
					t.Errorf("shows %q", gone)
				}
			}
		})
	}
}

func postedUntil(t *testing.T, tt *ui.Tester, posted <-chan func(), text string) {
	t.Helper()
	for tt.Frame(); !tt.HasText(text); tt.Frame() {
		waitPost(t, posted)()
	}
}

func TestTheShareControlsStayWhereTheyAre(t *testing.T) {
	f := loginsFixture(t)
	app := newApp(t, f)
	tt := sized(t, app, windowWidth, 1500, false)
	posted, hold := postLater(app), make(chan struct{})
	f.li.hold = hold
	app.Show(desktop.AccountsScreen)
	postedUntil(t, tt, posted, "Reading the sign-ins…")
	mustNotText(t, tt, "Reading the accounts…")
	if _, ok := tt.Find(studioSave); ok {
		t.Error("the share controls are there before the list above them")
	}
	close(hold)
	postedUntil(t, tt, posted, studioSave)
	before, _ := tt.Find(studioSave)
	app.Show(desktop.TasksScreen)
	tt.Frame()
	hold = make(chan struct{})
	defer close(hold)
	f.mu.Lock()
	f.li.hold = hold
	f.mu.Unlock()
	app.Show(desktop.AccountsScreen)
	postedUntil(t, tt, posted, studioSave)
	if again, _ := tt.Find(studioSave); again != before {
		t.Errorf("the share controls moved from %v to %v", before, again)
	}
}

func TestALateListOfAnotherFleetIsDropped(t *testing.T) {
	f := loginsFixture(t)
	away := errors.New("made up: no route to the board")
	f.li.readErr, f.acc.readErr = away, away
	app, tt := loginsPage(t, f)
	posted, hold, entered := postLater(app), make(chan struct{}), make(chan struct{}, 1)
	f.li.readErr, f.acc.readErr, f.li.hold, f.li.entered = nil, nil, hold, entered
	step(t, tt, "Retry")
	<-entered
	waitPost(t, posted)()
	app.Post = nil
	f.li.hold, f.li.entered = nil, nil
	f.li.data.Accounts = f.li.data.Accounts[:2]
	app.SelectFleet(secondID)
	app.Show(desktop.AccountsScreen)
	tt.Frame()
	mustText(t, tt, listOfLogins)
	close(hold)
	waitPost(t, posted)()
	tt.Frame()
	mustNotText(t, tt, "not signed in")
}

func TestALongNameHasATooltip(t *testing.T) {
	for whole, given := range map[string]func(*fixture){
		"claude (" + longLogin + ")": func(f *fixture) { f.li.data.Accounts[1].Name = longLogin },
		"codex (" + longLogin + ")":  func(f *fixture) { f.acc.data.Accounts[1].Harness, f.acc.data.Accounts[1].Name = "codex", longLogin },
		"Project " + longLogin:       func(f *fixture) { f.li.data.Projects = []string{longLogin} },
	} {
		t.Run(whole, func(t *testing.T) {
			f := loginsFixture(t)
			given(f)
			_, tt := loginsPage(t, f)
			shown := func() (n int) {
				for _, s := range tt.Texts() {
					if s == whole {
						n++
					}
				}
				return n
			}
			before := shown()
			at, _ := tt.Find(whole)
			tt.Move(at.X+20, at.Y+16)
			tt.Advance(time.Second)
			tt.Frame()
			if shown() <= before {
				t.Errorf("no tooltip with the whole name in %q", tt.Texts())
			}
		})
	}
}

func TestRetryReadsTheSignInsAgain(t *testing.T) {
	f := loginsFixture(t)
	away := errors.New("made up: no route to the board")
	f.li.readErr, f.acc.readErr = away, away
	_, tt := loginsPage(t, f)
	mustNotText(t, tt, listOfLogins)
	f.li.readErr, f.acc.readErr = nil, nil
	step(t, tt, "Retry")
	tt.Frame()
	mustText(t, tt, listOfLogins, studioSave)
}

func pollLogins(app *desktop.App) func() {
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	return func() {
		for range 30 {
			clock.Advance(desktop.FocusedRefresh)
		}
	}
}

func TestThePagePollsTheSignIns(t *testing.T) {
	f := signInFixture(t)
	app, tt := loginsPage(t, f)
	poll := pollLogins(app)
	f.mu.Lock()
	f.li.data.Accounts = slices.Clone(f.li.data.Accounts)
	f.li.data.Accounts[4].Why, f.li.data.Accounts[4].State = "", "ok"
	f.featuresErr = errors.New("made up: one read without an answer")
	f.mu.Unlock()
	poll()
	tt.Frame()
	mustNotText(t, tt, "not known")
	mustText(t, tt, "Add account", "Sign in")
	f.mu.Lock()
	f.features, f.featuresErr = nil, nil
	f.mu.Unlock()
	poll()
	tt.Frame()
	mustNotText(t, tt, "Add account")
}

func TestARemoteFleetAsksForNoSignIns(t *testing.T) {
	f := loginsFixture(t)
	for i := range f.fleets {
		f.fleets[i].Host = rtHostA
	}
	_, tt := loginsPage(t, f)
	mustText(t, tt, "claude (studio)")
	mustNotText(t, tt, listOfLogins)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls["logins"] > 0 {
		t.Errorf("a remote fleet was asked for its sign-ins: %v", f.calls)
	}
}

func TestTheAccountsPageOpensFromTheSidebarByKey(t *testing.T) {
	app, tt := accountsApp(t)
	for range 40 {
		if tt.Focused("Accounts") {
			break
		}
		press(tt, ui.KeyTab)
	}
	press(tt, ui.KeyEnter)
	if app.Screen != desktop.AccountsScreen {
		t.Fatalf("screen = %v, want the accounts page: %q", app.Screen, tt.Texts())
	}
	mustText(t, tt, listOfLogins)
}

func TestHTTPClientReadsTheSignIns(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/proof") {
			proof(w, r)
			return
		}
		asked = append(asked, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/"+fleetID+"/api/v1"))
		io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`"},"data":{"accounts":[{"harness":"codex","name":"work","state":"ok","unlisted":true,"uses":[{"fleet":"harbor","spare":true}]}]}}`)
	}))
	defer srv.Close()
	c := goldenClient(t, srv.URL)
	got, err := c.Logins(t.Context(), fleetID)
	if err != nil || len(got.Accounts) != 1 || !got.Accounts[0].Unlisted || !got.Accounts[0].Uses[0].Spare {
		t.Fatalf("read %+v, %v", got, err)
	}
	c.Paired = true
	if _, err := c.Logins(t.Context(), fleetID); err == nil || !slices.Equal(asked, []string{"GET /accounts/logins"}) {
		t.Errorf("asked %q; a paired client answered %v", asked, err)
	}
}

func accountsApp(t *testing.T) (*desktop.App, *ui.Tester) {
	t.Helper()
	app := newApp(t, loginsFixture(t))
	tt := newTester(app)
	tt.Frame()
	return app, tt
}

func TestScenesLogins(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, s := range []struct {
			name          string
			width, height int
		}{
			{"235-accounts-long-1100x760-", windowWidth, windowHeight},
			{"236-accounts-long-860x480-", desktop.MinWindowWidth, desktop.MinWindowHeight},
		} {
			t.Run(s.name+theme(dark), func(t *testing.T) {
				f := signInFixture(t)
				f.li.data.Accounts[1].Name = longLogin
				f.li.data.Accounts[2].Uses[0].Project = strings.Repeat("long-project-", 8)
				app := newApp(t, f)
				tt := sized(t, app, s.width, s.height, dark)
				app.Show(desktop.AccountsScreen)
				tt.Frame()
				shotSized(t, tt, s.name+theme(dark), s.width, s.height)
			})
		}
	}
}
