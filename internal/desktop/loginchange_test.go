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
	f.loginLog = append(f.loginLog, ch)
	if f.loginErr != nil {
		return desktop.Logins{}, f.loginErr
	}
	d := &f.li.data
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
	out := f.li.data
	out.Receipt = "made up receipt"
	out.Accounts = slices.Clone(out.Accounts)
	for i := range out.Accounts {
		out.Accounts[i].State = "not checked"
	}
	return out, nil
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
	if !tt.Focused(label) {
		t.Errorf("the focus is not on %q in %q", label, tt.Texts())
	}
}

const (
	moreStudio  = "More for Claude studio"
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
	mustText(t, tt, "A short name such as work: a–z, 0–9 and -. Hand keeps the account in ~/.claude-desk and adds it to accounts.json. A folder that is there already is used as it is.")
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
			mustText(t, tt, "Remove studio from Hand?", "Hand forgets the name. The folder /made/up/.claude-studio stays, and its login too unless you sign out.")
			wantLoginChanges(t, f)
			step(t, tt, c.press)
			tt.Frame()
			wantLoginChanges(t, f, c.want...)
			mustFocus(t, tt, c.focus)
			if _, ok := tt.Find(moreStudio); ok == (len(c.want) > 0) {
				t.Errorf("lists studio = %t", ok)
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
		mustText(t, tt, "Remove studio from Hand?", "made up refusal")
		mustFocus(t, tt, "Keep")
	})
	t.Run("the login of the terminal and a name that is not listed", func(t *testing.T) {
		_, tt := loginsPage(t, loginsFixture(t))
		for _, label := range []string{"More for Claude default", "More for Codex old"} {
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
		mustText(t, tt, "Remove studio from Hand?", c.busy)
		for _, name := range []string{"Remove", "Sign out and remove", "Keep"} {
			if name != c.press {
				step(t, tt, name)
			}
		}
		answered := waitPost(t, posted)
		wantLoginChanges(t, f, desktop.LoginChange{Verb: "remove", Harness: "claude", Account: "studio", SignOut: c.busy == "Signing out…"})
		mustText(t, tt, "Remove studio from Hand?", c.busy)
		app.Post = nil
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
	}
	for verb, want := range map[string]bool{"add": false, "remove": false, "default": true} {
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
			{"238-accounts-add-720x700-", 720, 700, func(t *testing.T, tt *ui.Tester) {
				step(t, tt, "Add account")
				typeIn(tt, "desk")
			}},
		} {
			t.Run(s.name+theme(dark), func(t *testing.T) {
				app := newApp(t, loginsFixture(t))
				tt := sized(t, app, s.width, s.height, dark)
				app.Show(desktop.AccountsScreen)
				tt.Frame()
				postLater(app)
				s.open(t, tt)
				tt.Frame()
				shotSized(t, tt, s.name+theme(dark), s.width, s.height)
			})
		}
	}
}
