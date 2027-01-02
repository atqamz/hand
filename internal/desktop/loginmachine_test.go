package desktop_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

const (
	listOfAttic  = "Accounts of attic"
	moreAttic    = "More for claude (studio) on attic"
	askAttic     = "Remove claude (studio) on attic from Hand?"
	checkAttic   = "Check again, accounts of attic"
	placeOfLogin = "Computer of the account: "
	signInSide   = "Sign in to claude (side) on attic"
)

func attic(edit func(*desktop.Machine)) []desktop.Machine {
	m := desktop.Machine{Name: "attic", State: "connected"}
	if edit != nil {
		edit(&m)
	}
	return []desktop.Machine{{Name: "studio-pc", State: "connected"}, m}
}

func awaySinceMorning(m *desktop.Machine) {
	m.State, m.LastSeen = "unreachable", "2026-11-01T09:12:00Z"
}

func atticFixture(t *testing.T) *fixture {
	t.Helper()
	inUTC(t)
	f := signInFixture(t)
	f.features = append(f.features, "runner_sign_in", "runner_accounts")
	f.li.far = map[string]desktop.Logins{"attic": {Accounts: []desktop.Login{
		{Harness: "claude", Name: "default", State: "not checked"},
		{Harness: "claude", Name: "studio", Folder: "/made/up/attic/claude-studio", State: "ok"},
		{Harness: "claude", Name: "side", Folder: "/made/up/attic/claude-side", State: "not signed in"},
		{Harness: "codex", Name: "default", State: "not checked"},
	}}}
	setStatus(f, func(st *desktop.Status) { st.Machines = attic(nil) })
	return f
}

func setAttic(app *desktop.App, tt *ui.Tester, edit func(*desktop.Machine)) {
	app.Status.Machines = attic(edit)
	tt.Frame()
	tt.Frame()
}

func pickAttic(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	mustFocus(t, tt, placeOfLogin+"This computer")
	for _, key := range []ui.Key{ui.KeyEnter, ui.KeyDown, ui.KeyEnter} {
		press(tt, key)
	}
	mustFocus(t, tt, placeOfLogin+"attic")
}

func wantChecks(t *testing.T, f *fixture, n int) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.li.checks) != n || slices.ContainsFunc(f.li.checks, func(m string) bool { return m != "attic" }) {
		t.Errorf("asked %q for their accounts, want attic %d times", f.li.checks, n)
	}
}

func TestTheAccountsPageShowsEachMachine(t *testing.T) {
	for _, c := range []struct {
		name   string
		given  func(*fixture)
		edit   func(*desktop.Machine)
		want   []string
		gone   []string
		checks int
	}{
		{"connected", nil, nil, []string{listOfAttic, "attic", "connected", "account claude (studio) on attic", moreAttic, signInSide}, nil, 1},
		{"a board that signs in on this computer only", func(f *fixture) {
			f.features = slices.DeleteFunc(f.features, func(s string) bool { return s == "runner_sign_in" })
		}, nil, []string{"attic", "connected", moreAttic, signInStudio}, []string{signInSide}, 1},
		{"away", nil, awaySinceMorning, []string{listOfAttic, "away since 09:12", "Its accounts can be changed when it is connected again."}, []string{checkAttic, moreAttic}, 0},
		{"another version", nil, func(m *desktop.Machine) { m.NeedsUpdate = true }, []string{"needs update", "It runs another version of Hand. Update Hand on it, then its accounts show here."}, []string{checkAttic, moreAttic}, 0},
		{"paired and never started", nil, func(m *desktop.Machine) { m.State = "paired" }, []string{"not connected", "Start `hand runner run` on it, then its accounts show here."}, []string{checkAttic, moreAttic}, 0},
		{"an older board", func(f *fixture) { f.features = f.features[:len(f.features)-1] }, nil, []string{"This board does not show the accounts of another machine; update hand and restart the board."}, []string{checkAttic, moreAttic}, 0},
		{"a broken file there", func(f *fixture) {
			f.li.far["attic"] = desktop.Logins{Accounts: f.li.far["attic"].Accounts[:1], Problem: "accounts.json: made up\x1b fault"}
		}, nil, []string{"accounts.json: made upU+001B fault"}, []string{moreAttic}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := atticFixture(t)
			if c.given != nil {
				c.given(f)
			}
			setStatus(f, func(st *desktop.Status) { st.Machines = attic(c.edit) })
			_, tt := loginsPage(t, f)
			tt.Frame()
			tt.Frame()
			mustText(t, tt, append(c.want, listOfLogins, moreStudio)...)
			for _, gone := range c.gone {
				mustNotText(t, tt, gone)
			}
			wantChecks(t, f, c.checks)
		})
	}
}

func TestAMachineThatGoesAwayKeepsItsRowsAndIsAskedAgainWhenItIsBack(t *testing.T) {
	f := atticFixture(t)
	app, tt := loginsPage(t, f)
	tt.Frame()
	step(t, tt, moreAttic, "Remove…")
	mustText(t, tt, askAttic)
	setAttic(app, tt, awaySinceMorning)
	mustText(t, tt, "away since 09:12", "account claude (studio) on attic", askAttic)
	step(t, tt, "Remove", "Sign out and remove")
	wantLoginChanges(t, f)
	step(t, tt, "Keep")
	tt.Frame()
	mustNotText(t, tt, askAttic)
	mustFocus(t, tt, "Add account")
	wantChecks(t, f, 1)
	setAttic(app, tt, nil)
	wantChecks(t, f, 2)
	pollLogins(app)
	tt.Frame()
	wantChecks(t, f, 2)
	step(t, tt, checkAttic)
	wantChecks(t, f, 3)
}

func TestAnAccountOfAMachineIsAddedAndRemovedByKeyboard(t *testing.T) {
	f := atticFixture(t)
	app, tt := loginsPage(t, f)
	tt.Frame()
	step(t, tt, "Add account")
	mustFocus(t, tt, nameOfLogin)
	typeIn(tt, "desk")
	pickAttic(t, tt)
	mustText(t, tt, "A short name such as work: a–z, 0–9 and -. Hand keeps the account in its own folder on attic, as accounts/claude-desk, and adds it to accounts.json there. A folder that is there already is used as it is.")
	press(tt, ui.KeyTab)
	press(tt, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "Sign in to claude (desk) on attic")
	mustFocus(t, tt, claudeScreen)
	press(tt, ui.KeyF6)
	tt.Frame()
	step(t, tt, "Cancel sign-in")
	tt.Frame()
	wantSteps(t, f, desktop.SignInStep{Harness: "claude", Account: "desk", Machine: "attic"}, desktop.SignInStep{Verb: "/stop", ID: "made-up"})
	add := desktop.LoginChange{Verb: "add", Harness: "claude", Account: "desk", Machine: "attic"}
	wantLoginChanges(t, f, add)
	mustText(t, tt, "account claude (desk) on attic")
	if slices.Contains(tt.Texts(), "More for claude (desk)") {
		t.Error("the account shows under this computer")
	}
	mustFocus(t, tt, "More for claude (desk) on attic")

	step(t, tt, moreAttic, "Remove…")
	mustFocus(t, tt, "Keep")
	mustText(t, tt, "Hand forgets the name. The folder /made/up/attic/claude-studio on attic stays, and its login too unless you sign out.")
	pollLogins(app)
	tt.Frame()
	press(tt, ui.KeyTab)
	press(tt, ui.KeyEnter)
	tt.Frame()
	wantLoginChanges(t, f, add, desktop.LoginChange{Verb: "remove", Harness: "claude", Account: "studio", Machine: "attic", SignOut: true})
	mustNotText(t, tt, moreAttic)
	mustText(t, tt, moreStudio)
}

func TestASignInOnAMachineNamesItAndReadsItsListAgain(t *testing.T) {
	f := atticFixture(t)
	f.li.far["attic"].Accounts[3] = desktop.Login{Harness: "codex", Name: "yard", State: "not signed in"}
	app, tt := loginsPage(t, f)
	tt.Frame()
	step(t, tt, "Sign in to codex (yard) on attic")
	tt.Frame()
	mustText(t, tt, "Sign in to codex (yard) on attic", "This is Codex's own screen on attic. Type in it as in a terminal. A link opens with a click, and a code that it shows goes into the browser: mark it here and copy it.")
	poll := pollLogins(app)
	f.mu.Lock()
	f.si.now.SignedIn = true
	f.si.now.Revision++
	f.li.far["attic"].Accounts[3].State = "ok"
	f.mu.Unlock()
	poll()
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "codex (yard) on attic is signed in. Answer what Codex still asks, or press Finish.")
	wantChecks(t, f, 1)
	step(t, tt, "Finish")
	tt.Frame()
	wantChecks(t, f, 2)
	mustFocus(t, tt, "More for codex (yard) on attic")
	mustNotText(t, tt, "Sign in to codex (yard) on attic")

	step(t, tt, "More for codex (yard) on attic", "Sign in again")
	tt.Frame()
	f.mu.Lock()
	f.si.now.Running, f.si.now.Why = false, "made up"
	f.si.now.Revision++
	f.mu.Unlock()
	poll()
	tt.Frame()
	tt.Frame()
	step(t, tt, "Try again")
	tt.Frame()
	mustText(t, tt, "Sign in to codex (yard) on attic", "Cancel sign-in")
	yard := desktop.SignInStep{Harness: "codex", Account: "yard", Machine: "attic"}
	wantSteps(t, f, yard, desktop.SignInStep{Verb: "/stop", ID: "made-up"}, yard, yard)
}

func TestAChangeWithoutAnAnswerIsNotCalledRefusedAndTheListIsReadAgain(t *testing.T) {
	const unknown = "attic did not answer, so the change may or may not have been made; check its accounts again"
	add := func(t *testing.T, tt *ui.Tester) {
		step(t, tt, "Add account")
		typeIn(tt, "desk")
		pickAttic(t, tt)
		step(t, tt, "Add and sign in")
	}
	remove := func(t *testing.T, tt *ui.Tester) { step(t, tt, moreAttic, "Remove…", "Remove") }
	for _, c := range []struct {
		name   string
		do     func(*testing.T, *ui.Tester)
		stay   bool
		gone   bool
		checks int
	}{
		{"add", add, false, false, 2},
		{"remove", remove, false, false, 2},
		{"add and stay on the page", add, true, false, 2},
		{"remove and stay on the page", remove, true, false, 2},
		{"add on a machine that is unpaired meanwhile", add, true, true, 1},
		{"remove on a machine that is unpaired meanwhile", remove, true, true, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := atticFixture(t)
			app, tt := loginsPage(t, f)
			tt.Frame()
			f.loginErr = &desktop.APIError{Status: 504, Code: "no_answer", Message: unknown}
			posted := postLater(app)
			c.do(t, tt)
			answered := waitPost(t, posted)
			app.Post = nil
			if !c.stay {
				app.Show(desktop.TasksScreen)
			}
			if c.gone {
				app.Status.Machines = app.Status.Machines[:1]
			}
			tt.Frame()
			answered()
			tt.Frame()
			if f.loginLog[0].Machine != "attic" {
				t.Fatalf("sent %+v", f.loginLog)
			}
			if !c.stay {
				mustText(t, tt, "The list of accounts of attic may not have been changed")
				wantChecks(t, f, 1)
				app.Show(desktop.AccountsScreen)
			}
			tt.Frame()
			tt.Frame()
			mustText(t, tt, unknown)
			wantChecks(t, f, c.checks)
		})
	}
}

func TestACheckThatCrossesAChangeBringsNoAccountBack(t *testing.T) {
	t.Run("the check began first", func(t *testing.T) {
		f := atticFixture(t)
		app, tt := loginsPage(t, f)
		tt.Frame()
		posted := postLater(app)
		step(t, tt, checkAttic)
		late := waitPost(t, posted)
		app.Post = nil
		step(t, tt, moreAttic, "Remove…", "Remove")
		tt.Frame()
		mustNotText(t, tt, moreAttic)
		late()
		tt.Frame()
		mustNotText(t, tt, moreAttic)
	})
	t.Run("the machine comes back during the change", func(t *testing.T) {
		f := atticFixture(t)
		app, tt := loginsPage(t, f)
		tt.Frame()
		posted := postLater(app)
		step(t, tt, moreAttic, "Remove…", "Remove")
		done := waitPost(t, posted)
		app.Post = nil
		setAttic(app, tt, awaySinceMorning)
		setAttic(app, tt, nil)
		wantChecks(t, f, 1)
		mustText(t, tt, "Removing…")
		done()
		tt.Frame()
		mustNotText(t, tt, moreAttic)
	})
	for name, early := range map[string]bool{"a sign-in ends and the check answers at once": true, "a sign-in ends and the check answers after the page": false} {
		t.Run(name, func(t *testing.T) {
			f := atticFixture(t)
			app, tt := loginsPage(t, f)
			tt.Frame()
			posted := postLater(app)
			step(t, tt, checkAttic)
			late := waitPost(t, posted)
			app.Post = nil
			step(t, tt, signInSide)
			tt.Frame()
			f.li.far["attic"].Accounts[2].State = "ok"
			posted = postLater(app)
			step(t, tt, "Cancel sign-in")
			ended := waitPost(t, posted)
			app.Post = nil
			ended()
			if early {
				late()
			}
			tt.Frame()
			tt.Frame()
			if !early {
				late()
				tt.Frame()
			}
			wantChecks(t, f, 3)
			mustText(t, tt, moreAttic)
			mustNotText(t, tt, signInSide)
		})
	}
}

func TestNothingIsAddedOnAMachineThatWent(t *testing.T) {
	for name, machines := range map[string][]desktop.Machine{"away": attic(awaySinceMorning), "removed": attic(nil)[:1]} {
		t.Run(name, func(t *testing.T) {
			f := atticFixture(t)
			app, tt := loginsPage(t, f)
			tt.Frame()
			step(t, tt, "Add account")
			typeIn(tt, "desk")
			pickAttic(t, tt)
			app.Status.Machines = machines
			tt.Frame()
			mustText(t, tt, placeOfLogin+"attic ("+name+")")
			step(t, tt, "Add and sign in", "Name of the account")
			press(tt, ui.KeyEnter)
			wantLoginChanges(t, f)
			mustText(t, tt, "Add and sign in")
		})
	}
}

func TestALateListOfAMachineOfAnotherFleetIsDropped(t *testing.T) {
	f := atticFixture(t)
	second := f.status[secondID]
	second.Machines = attic(nil)
	f.status[secondID] = second
	app, tt := loginsPage(t, f)
	tt.Frame()
	posted := postLater(app)
	step(t, tt, checkAttic)
	late := waitPost(t, posted)
	app.Post = nil
	f.li.far["attic"] = desktop.Logins{Accounts: []desktop.Login{{Harness: "codex", Name: "yard", State: "ok"}}}
	app.SelectFleet(secondID)
	app.Show(desktop.AccountsScreen)
	app.Status = second
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "account codex (yard) on attic")
	late()
	tt.Frame()
	mustText(t, tt, "account codex (yard) on attic")
	mustNotText(t, tt, moreAttic)
}

func TestScenesMachineLogins(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, s := range []struct {
			name          string
			width, height int
			open          func(*testing.T, *ui.Tester)
		}{
			{"250-accounts-machines-960x1500-", 960, 1500, func(*testing.T, *ui.Tester) {}},
			{"251-accounts-machines-720x1500-", 720, 1500, func(t *testing.T, tt *ui.Tester) { step(t, tt, moreAttic, "Remove…") }},
			{"252-accounts-machine-add-720x700-", 720, 700, func(t *testing.T, tt *ui.Tester) {
				step(t, tt, "Add account")
				typeIn(tt, "desk")
				pickAttic(t, tt)
			}},
		} {
			t.Run(s.name+theme(dark), func(t *testing.T) {
				f := atticFixture(t)
				f.li.data.Accounts = f.li.data.Accounts[:3]
				f.li.far["attic"].Accounts[2].Name = longLogin
				shed, loft := desktop.Machine{Name: "shed", State: "connected"}, desktop.Machine{Name: strings.Repeat("loft-", 12) + "pc", State: "connected", NeedsUpdate: true}
				f.li.far["shed"] = desktop.Logins{Accounts: []desktop.Login{{Harness: "claude", Name: "default", State: "not checked"}, {Harness: "claude", Name: "studio", State: "not signed in"}}}
				setStatus(f, func(st *desktop.Status) { st.Machines = append(attic(nil), shed, loft) })
				app := newApp(t, f)
				tt := sized(t, app, s.width, s.height, dark)
				app.Show(desktop.AccountsScreen)
				tt.Frame()
				tt.Frame()
				awaySinceMorning(&app.Status.Machines[2])
				s.open(t, tt)
				tt.Frame()
				shotSized(t, tt, s.name+theme(dark), s.width, s.height)
			})
		}
	}
}
