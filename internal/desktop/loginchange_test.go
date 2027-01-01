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

func (f *fixture) LoginsRun(ctx context.Context, id string, ch desktop.LoginChange) (desktop.Logins, error) {
	f.note("logins:run")
	f.mu.Lock()
	defer f.mu.Unlock()
	if ch.Verb == "check" {
		f.li.checks = append(f.li.checks, ch.Machine)
		return madeUpCopy(f.li.far[ch.Machine]), f.li.readErr
	}
	f.loginLog = append(f.loginLog, ch)
	if f.loginErr != nil {
		return desktop.Logins{}, f.loginErr
	}
	if f.loginUnread {
		return desktop.Logins{Receipt: "made up receipt", Warn: "made up: not read back"}, nil
	}
	d := &f.li.data
	if ch.Machine != "" {
		far := f.li.far[ch.Machine]
		d = &far
		defer func() { f.li.far[ch.Machine] = far }()
	}
	switch ch.Verb {
	case "add":
		d.Accounts = append(slices.Clone(d.Accounts), desktop.Login{Harness: ch.Harness, Name: ch.Account, State: "not signed in"})
	case "remove":
		d.Accounts = slices.DeleteFunc(slices.Clone(d.Accounts), func(l desktop.Login) bool { return l.Harness == ch.Harness && l.Name == ch.Account })
	case "default":
		d.Defaults = slices.DeleteFunc(slices.Clone(d.Defaults), func(c desktop.LoginChoice) bool { return c.Harness == ch.Harness && c.Project == ch.Project })
		if ch.Account != "" {
			d.Defaults = append(d.Defaults, desktop.LoginChoice{Harness: ch.Harness, Project: ch.Project, Account: ch.Account})
		}
	}
	out := madeUpCopy(*d)
	out.Receipt, out.Warn = "made up receipt", f.loginWarn
	if ch.Machine != "" {
		return out, nil
	}
	for i := range out.Accounts {
		out.Accounts[i].State = "not checked"
	}
	return out, nil
}

func madeUpCopy(d desktop.Logins) desktop.Logins {
	d.Accounts = slices.Clone(d.Accounts)
	return d
}

func wantLoginChanges(t *testing.T, f *fixture, want ...desktop.LoginChange) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.loginLog, want) {
		t.Fatalf("sent %+v, want %+v", f.loginLog, want)
	}
}

func mustFocus(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if !tt.Focused(label) || tt.Focused(listOfLogins) {
		t.Errorf("the focus is not on %q in %q", label, tt.Texts())
	}
}

const (
	askStudio   = "Remove claude (studio) from Hand?"
	moreStudio  = "More for claude (studio)"
	studioWork  = "Claude account of Project garden: studio"
	fleetCodex  = "Codex account of Fleet golden: work"
	nameOfLogin = "Name of the account"
)

func removeStudio(t *testing.T, tt *ui.Tester) {
	t.Helper()
	step(t, tt, moreStudio, "Remove…")
	mustFocus(t, tt, "Keep")
}

func TestAnAccountIsAddedByKeyboard(t *testing.T) {
	f := loginsFixture(t)
	_, tt := loginsPage(t, f)
	step(t, tt, "Add account")
	mustFocus(t, tt, nameOfLogin)
	press(tt, ui.KeyEnter)
	wantLoginChanges(t, f)
	typeIn(tt, " desk ")
	mustText(t, tt, "A short name such as work: a–z, 0–9 and -. Hand keeps the account in its own folder, as accounts/claude-desk, and adds it to accounts.json. A folder that is there already is used as it is.")
	f.loginErr = madeUpRefusal
	press(tt, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "made up refusal")
	mustFocus(t, tt, nameOfLogin)
	f.loginErr = nil
	press(tt, ui.KeyEnter)
	tt.Frame()
	add := desktop.LoginChange{Verb: "add", Harness: "claude", Account: "desk"}
	wantLoginChanges(t, f, add, add)
	mustText(t, tt, "desk", "made up receipt", "signed in")
	mustNotText(t, tt, "made up refusal")
	mustFocus(t, tt, "Add account")
}

func TestAnAccountIsRemovedOnlyAfterTheQuestion(t *testing.T) {
	remove := desktop.LoginChange{Verb: "remove", Harness: "claude", Account: "studio"}
	out := remove
	out.SignOut = true
	for _, c := range []struct {
		name, press string
		want        []desktop.LoginChange
		focus       string
	}{
		{"keep", "Keep", nil, moreStudio},
		{"remove", "Remove", []desktop.LoginChange{remove}, "Add account"},
		{"sign out and remove", "Sign out and remove", []desktop.LoginChange{out}, "Add account"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := loginsFixture(t)
			_, tt := loginsPage(t, f)
			removeStudio(t, tt)
			mustText(t, tt, askStudio, "Hand forgets the name. The folder /made/up/accounts/claude-studio stays, and its login too unless you sign out.")
			wantLoginChanges(t, f)
			if labels := slices.DeleteFunc(tt.Texts(), func(s string) bool { return s != askStudio }); len(labels) != 2 {
				t.Errorf("the card is not called %q in %q", askStudio, tt.Texts())
			}
			f.loginWarn = "made up warning"
			step(t, tt, c.press)
			tt.Frame()
			wantLoginChanges(t, f, c.want...)
			mustFocus(t, tt, c.focus)
			if _, ok := tt.Find(moreStudio); ok == (len(c.want) > 0) {
				t.Errorf("lists studio = %t", ok)
			}
			if len(c.want) > 0 {
				mustText(t, tt, "made up receipt", "made up warning")
			}
		})
	}
	t.Run("refused", func(t *testing.T) {
		f := loginsFixture(t)
		f.loginErr = madeUpRefusal
		_, tt := loginsPage(t, f)
		removeStudio(t, tt)
		step(t, tt, "Remove")
		tt.Frame()
		mustText(t, tt, askStudio, "made up refusal")
		mustFocus(t, tt, "Keep")
	})
	t.Run("the spare", func(t *testing.T) {
		_, tt := loginsPage(t, loginsFixture(t))
		step(t, tt, "More for claude (side)", "Remove…")
		mustText(t, tt, "Hand forgets the name. The folder /made/up/accounts/claude-side stays, and its login too unless you sign out. The spare account is then off.")
	})
	t.Run("removed elsewhere and added again", func(t *testing.T) {
		f := loginsFixture(t)
		app, tt := loginsPage(t, f)
		poll := pollLogins(app)
		removeStudio(t, tt)
		all := f.li.data.Accounts
		unlisted := slices.Clone(all)
		unlisted[2].Unlisted = true
		for _, listed := range [][]desktop.Login{unlisted, all} {
			f.li.data.Accounts = listed
			poll()
			tt.Frame()
			mustNotText(t, tt, askStudio)
		}
		mustFocus(t, tt, "Add account")
	})
	t.Run("no answer", func(t *testing.T) {
		f := loginsFixture(t)
		_, tt := loginsPage(t, f)
		removeStudio(t, tt)
		f.loginErr = errors.New("made up: the connection closed")
		step(t, tt, "Remove")
		tt.Frame()
		lost := "made up: the connection closed. Check Accounts for what is set now."
		if said := slices.DeleteFunc(tt.Texts(), func(s string) bool { return s != lost }); len(said) != 1 {
			t.Errorf("says %d times that there was no answer in %q", len(said), tt.Texts())
		}
		mustText(t, tt, askStudio)
		f.loginErr = nil
		step(t, tt, "Keep", fleetCodex)
		mustText(t, tt, lost)
		press(tt, ui.KeyHome)
		press(tt, ui.KeyEnter)
		tt.Frame()
		tt.Frame()
		mustText(t, tt, "made up receipt")
		mustNotText(t, tt, lost)
	})
	t.Run("gone without an answer", func(t *testing.T) {
		f := loginsFixture(t)
		_, tt := loginsPage(t, f)
		removeStudio(t, tt)
		f.loginErr = errors.New("made up: the connection closed")
		f.li.data.Accounts = slices.Delete(slices.Clone(f.li.data.Accounts), 2, 3)
		step(t, tt, "Remove")
		tt.Frame()
		mustNotText(t, tt, askStudio)
		mustText(t, tt, "made up: the connection closed. Check Accounts for what is set now.")
	})
	t.Run("the login of the terminal and a name that is not listed", func(t *testing.T) {
		_, tt := loginsPage(t, loginsFixture(t))
		for _, label := range []string{"More for claude (default)", "More for codex (old)"} {
			if _, ok := tt.Find(label); ok {
				t.Errorf("shows %q", label)
			}
		}
	})
}

func TestNewWorkUsesTheChosenAccount(t *testing.T) {
	for _, c := range []struct {
		name, open string
		keys       []ui.Key
		want       desktop.LoginChange
		shows      string
	}{
		{"fleet", fleetCodex, []ui.Key{ui.KeyHome, ui.KeyEnter}, desktop.LoginChange{Verb: "default", Harness: "codex"}, "Codex account of Fleet golden: default"},
		{"project as the fleet", studioWork, []ui.Key{ui.KeyHome, ui.KeyEnter}, desktop.LoginChange{Verb: "default", Harness: "claude", Project: "garden"}, "Claude account of Project garden: as the fleet"},
		{"project default", studioWork, []ui.Key{ui.KeyHome, ui.KeyDown, ui.KeyEnter}, desktop.LoginChange{Verb: "default", Harness: "claude", Project: "garden", Account: "default"}, "Claude account of Project garden: default"},
		{"project other", studioWork, []ui.Key{ui.KeyHome, ui.KeyDown, ui.KeyDown, ui.KeyEnter}, desktop.LoginChange{Verb: "default", Harness: "claude", Project: "garden", Account: "side"}, "Claude account of Project garden: side"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, fail := range []error{nil, madeUpRefusal} {
				f := loginsFixture(t)
				f.loginErr = fail
				_, tt := loginsPage(t, f)
				step(t, tt, c.open)
				for _, key := range c.keys {
					press(tt, key)
				}
				tt.Frame()
				tt.Frame()
				wantLoginChanges(t, f, c.want)
				shows := c.shows
				if fail != nil {
					shows = c.open
					mustText(t, tt, "made up refusal")
				}
				mustFocus(t, tt, shows)
			}
		})
	}
	t.Run("no longer listed", func(t *testing.T) {
		f := loginsFixture(t)
		f.li.data.Defaults[0].Account = "gone"
		_, tt := loginsPage(t, f)
		if _, ok := tt.Find("Claude account of Project garden: gone (not listed)"); !ok {
			t.Errorf("hides the account that is gone: %q", tt.Texts())
		}
		wantLoginChanges(t, f)
	})
}

func TestAChoiceIsSentOnceWhateverTheAnswer(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"refused", madeUpRefusal, "made up refusal"},
		{"lost", errors.New("made up: the connection closed"), "made up: the connection closed. Check Accounts for what is set now."},
		{"not readable", &desktop.AppliedUnread{}, "The board took the change but its answer could not be read"},
		{"accepted without the list", nil, "made up: not read back"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := loginsFixture(t)
			f.loginErr, f.loginUnread = c.err, c.err == nil
			app, tt := loginsPage(t, f)
			posted := postLater(app)
			step(t, tt, studioWork)
			press(tt, ui.KeyHome)
			press(tt, ui.KeyEnter)
			waitPost(t, posted)()
			tt.Frame()
			tt.Frame()
			mustText(t, tt, c.want, studioWork)
			waitPost(t, posted)()
			tt.Frame()
			mustText(t, tt, c.want)
			wantLoginChanges(t, f, desktop.LoginChange{Verb: "default", Harness: "claude", Project: "garden"})
		})
	}
}

func TestAnotherFleetAndBackDuringARemoval(t *testing.T) {
	remove := desktop.LoginChange{Verb: "remove", Harness: "claude", Account: "studio", SignOut: true}
	for _, listed := range []bool{true, false} {
		for _, fail := range []error{nil, madeUpRefusal} {
			f := loginsFixture(t)
			all := f.li.data.Accounts
			f.loginErr = fail
			app, tt := loginsPage(t, f)
			removeStudio(t, tt)
			posted := postLater(app)
			step(t, tt, "Sign out and remove")
			answered := waitPost(t, posted)
			app.Post = nil
			f.li.data.Accounts = all
			if !listed {
				f.li.data.Accounts = slices.Delete(slices.Clone(all), 2, 3)
			}
			app.SelectFleet(secondID)
			app.Show(desktop.AccountsScreen)
			tt.Frame()
			mustNotText(t, tt, "Signing out…")
			app.SelectFleet(fleetID)
			app.Show(desktop.AccountsScreen)
			tt.Frame()
			if listed {
				mustText(t, tt, askStudio, "Signing out…")
				step(t, tt, "Remove")
			} else {
				mustText(t, tt, "Hand removes claude (studio). This can take a minute.")
			}
			step(t, tt, "Add account")
			mustNotText(t, tt, nameOfLogin)
			wantLoginChanges(t, f, remove)
			if fail != nil {
				f.li.data.Accounts = all
			} else {
				f.li.data.Accounts = slices.Delete(slices.Clone(all), 2, 3)
			}
			answered()
			tt.Frame()
			mustNotText(t, tt, "Signing out…")
			mustNotText(t, tt, "Hand removes")
			if fail != nil {
				mustText(t, tt, askStudio, "made up refusal")
			} else {
				mustNotText(t, tt, askStudio)
			}
			wantLoginChanges(t, f, remove)
		}
	}
}

func TestAnotherFleetAndBackDuringAnAddition(t *testing.T) {
	f := loginsFixture(t)
	app, tt := loginsPage(t, f)
	step(t, tt, "Add account")
	typeIn(tt, "desk")
	posted := postLater(app)
	press(tt, ui.KeyEnter)
	answered := waitPost(t, posted)
	app.Post = nil
	app.SelectFleet(secondID)
	app.Show(desktop.AccountsScreen)
	tt.Frame()
	mustNotText(t, tt, "Adding…")
	app.SelectFleet(fleetID)
	app.Show(desktop.AccountsScreen)
	tt.Frame()
	mustText(t, tt, nameOfLogin, "desk", "Adding…")
	answered()
	tt.Frame()
	mustNotText(t, tt, nameOfLogin)
	wantLoginChanges(t, f, desktop.LoginChange{Verb: "add", Harness: "claude", Account: "desk"})
}

func TestALateAnswerToAChangeOfAnotherFleetIsDropped(t *testing.T) {
	f := loginsFixture(t)
	app, tt := loginsPage(t, f)
	removeStudio(t, tt)
	posted := postLater(app)
	step(t, tt, "Remove")
	answered := waitPost(t, posted)
	app.Post = nil
	app.SelectFleet(secondID)
	app.Show(desktop.AccountsScreen)
	tt.Frame()
	reads := f.calls["logins"]
	answered()
	tt.Frame()
	mustNotText(t, tt, "made up receipt")
	if n := f.calls["logins"]; n != reads {
		t.Errorf("the answer for another fleet led to %d reads here", n-reads)
	}
}

func TestTheChoicesStandUnderTheNameOfTheProject(t *testing.T) {
	app := newApp(t, loginsFixture(t))
	tt := sized(t, app, 960, 1500, false)
	app.Show(desktop.AccountsScreen)
	tt.Frame()
	row, _ := tt.Find("Project garden")
	choice, ok := tt.Find(studioWork)
	if !ok || choice.X != row.X || choice.Y < row.Y+20 {
		t.Errorf("the choice at %v leaves no line for the name of the row at %v", choice, row)
	}
}

func TestOneChangeOfTheAccountsAtATime(t *testing.T) {
	lost := errors.New("made up: the connection closed")
	for _, c := range []struct {
		err                error
		press, busy, title string
	}{
		{madeUpRefusal, "Remove", "Removing…", "The list of accounts was not changed"},
		{lost, "Sign out and remove", "Signing out…", "The list of accounts may not have been changed"},
	} {
		f := loginsFixture(t)
		f.loginErr = c.err
		app, tt := loginsPage(t, f)
		removeStudio(t, tt)
		posted := postLater(app)
		step(t, tt, c.press)
		tt.Frame()
		mustText(t, tt, askStudio, c.busy)
		for _, name := range []string{"Remove", "Sign out and remove", "Keep"} {
			if name != c.press {
				step(t, tt, name)
			}
		}
		answered := waitPost(t, posted)
		wantLoginChanges(t, f, desktop.LoginChange{Verb: "remove", Harness: "claude", Account: "studio", SignOut: c.busy == "Signing out…"})
		mustText(t, tt, askStudio, c.busy)
		app.Post = nil
		reads := f.calls["logins"]
		app.Show(desktop.AccountsScreen)
		pollLogins(app)()
		tt.Frame()
		mustText(t, tt, askStudio, c.busy)
		if n := f.calls["logins"]; n != reads {
			t.Errorf("read the list %d times while a change runs", n-reads)
		}
		app.Show(desktop.TasksScreen)
		tt.Frame()
		answered()
		tt.Frame()
		mustText(t, tt, c.title)
	}
}

func TestHTTPClientChangesTheAccounts(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/proof") {
			proof(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/session") {
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`"},"data":{"csrf":"made-up-csrf"}}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, strings.TrimSpace(r.Method+" "+strings.TrimPrefix(r.URL.Path, "/"+fleetID+"/api/v1")+" "+string(body)))
		io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`"},"receipt":"made up receipt","warn":"made up warning","data":{"accounts":[],"projects":["pier"],"defaults":[]}}`)
	}))
	defer srv.Close()
	c, limits := goldenClient(t, srv.URL), deadlineRecorder{}
	c.HTTP = &http.Client{Timeout: time.Minute, Transport: limits}
	for _, ch := range []desktop.LoginChange{
		{Verb: "add", Harness: "codex", Account: "work"},
		{Verb: "remove", Harness: "codex", Account: "work"},
		{Verb: "remove", Harness: "codex", Account: "work", SignOut: true},
		{Verb: "default", Harness: "codex", Account: "work", Project: "pier"},
		{Verb: "default", Harness: "codex"},
		{Verb: "check", Machine: "attic"},
		{Verb: "add", Harness: "codex", Account: "work", Machine: "attic"},
	} {
		if got, err := c.LoginsRun(t.Context(), fleetID, ch); err != nil || !slices.Equal(got.Projects, []string{"pier"}) || got.Receipt != "made up receipt" || got.Warn != "made up warning" {
			t.Fatalf("%+v = %+v, %v", ch, got, err)
		}
	}
	want := []string{
		`POST /accounts/add {"account":"work","harness":"codex"}`,
		`POST /accounts/remove {"account":"work","harness":"codex"}`,
		`POST /accounts/remove {"account":"work","harness":"codex","sign_out":true}`,
		`POST /accounts/default {"account":"work","harness":"codex","project":"pier"}`,
		`POST /accounts/default {"account":"","harness":"codex"}`,
		`POST /accounts/check {"machine":"attic"}`,
		`POST /accounts/add {"account":"work","harness":"codex","machine":"attic"}`,
	}
	for verb, want := range map[string]bool{"add": false, "check": false, "remove": false, "default": true} {
		if _, limited := limits["/"+fleetID+"/api/v1/accounts/"+verb]; limited != want {
			t.Errorf("%s is held to the client's own limit: %t, want %t", verb, limited, want)
		}
	}
	c.Paired = true
	_, err := c.LoginsRun(t.Context(), fleetID, desktop.LoginChange{Verb: "default", Harness: "codex"})
	if err == nil || !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q; a paired client answered %v", sent, want, err)
	}
}

func TestScenesLoginChanges(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, s := range []struct {
			name          string
			width, height int
			open          func(*testing.T, *ui.Tester)
		}{
			{"237-accounts-remove-1100x760-", windowWidth, windowHeight, removeStudio},
			{"239-accounts-sign-out-720x700-", 720, 700, func(t *testing.T, tt *ui.Tester) {
				removeStudio(t, tt)
				step(t, tt, "Sign out and remove")
			}},
			{"240-accounts-work-960x1000-", 960, 1000, func(*testing.T, *ui.Tester) {}},
			{"238-accounts-add-720x700-", 720, 700, func(t *testing.T, tt *ui.Tester) {
				step(t, tt, "Add account")
				typeIn(tt, "desk")
			}},
			{"247-accounts-sign-in-refused-720x700-", 720, 700, func(t *testing.T, tt *ui.Tester) { step(t, tt, "Sign in to claude (studio)") }},
		} {
			t.Run(s.name+theme(dark), func(t *testing.T) {
				f := signInFixture(t)
				f.li.data.Projects = []string{"garden", strings.Repeat("long-project-", 8)}
				app := newApp(t, f)
				tt := sized(t, app, s.width, s.height, dark)
				app.Show(desktop.AccountsScreen)
				tt.Frame()
				if f.si.err = madeUpRefusal; !strings.HasPrefix(s.name, "247") {
					postLater(app)
				}
				s.open(t, tt)
				tt.Frame()
				shotSized(t, tt, s.name+theme(dark), s.width, s.height)
			})
		}
	}
}
