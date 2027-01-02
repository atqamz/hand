package desktop_test

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

//go:embed testdata/sign-in-question.txt
var signInQuestion string

const (
	signInURL  = "https://sign-in.example/oauth/authorize?code=true&client_id=pretend&response_type=code&redirect_uri=https%3A%2F%2Fsign-in.example%2Fcallback&scope=user%3Aprofile&state=pretend"
	signInText = "\x1b[1mWelcome to Claude Code\x1b[0m\n\n Browser didn't open? Use the url below to sign in\n\nhttps://sign-in.example/oauth/authorize?code=true&client_id=pretend&response_typ\ne=code&redirect_uri=https%3A%2F%2Fsign-in.example%2Fcallback&scope=user%3Aprofil\ne&state=pretend\n\n\n \x1b[36mPaste code here if prompted >\x1b[0m "
)

type signInFake struct {
	now     *desktop.SignIn
	log     []desktop.SignInStep
	err     error
	readErr error
	opens   time.Duration
}

func (f *fixture) signIn(now *desktop.SignIn) *desktop.SignIn {
	if now == nil {
		return nil
	}
	got := *now
	return &got
}

func (f *fixture) SignIn(ctx context.Context, id string, after int64) (*desktop.SignIn, error) {
	f.note("sign-in")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.signIn(f.si.now), f.si.readErr
}

func (f *fixture) SignInRun(ctx context.Context, id string, step desktop.SignInStep) (*desktop.SignIn, error) {
	f.note("sign-in:run")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.si.log = append(f.si.log, step)
	if f.si.err != nil {
		return nil, f.si.err
	}
	switch step.Verb {
	case "":
		until, _ := ctx.Deadline()
		f.si.opens = time.Until(until)
		now := signInRunning(signInText, 9, 31)
		now.Harness, now.Account, now.Machine = step.Harness, step.Account, step.Machine
		f.si.now = &now
	case "/stop":
		f.si.now = nil
	}
	return f.signIn(f.si.now), nil
}

func signInRunning(screen string, line, column int) desktop.SignIn {
	return desktop.SignIn{ID: "made-up", Harness: "claude", Account: "studio", Running: true, Screen: desktop.Secret(screen),
		Cursor: &desktop.SignInCursor{Line: line, Column: column}, Revision: 1}
}

func signInFixture(t *testing.T) *fixture {
	t.Helper()
	f := loginsFixture(t)
	f.features = append(f.features, "account_sign_in")
	return f
}

const (
	claudeScreen = "Claude's sign-in screen"
	signInStudio = "Sign in to claude (studio)"
	openSignIn   = "Open sign-in.example"
)

func signInPage(t *testing.T, f *fixture) (*desktop.App, *ui.Tester) {
	t.Helper()
	app, tt := loginsPage(t, f)
	step(t, tt, signInStudio)
	tt.Frame()
	tt.Frame()
	mustFocus(t, tt, claudeScreen)
	if longest := 142 * time.Second; f.si.opens <= longest {
		t.Errorf("the window waits %v for a start that can take %v", f.si.opens, longest)
	}
	f.si.log = nil
	return app, tt
}

func wantSteps(t *testing.T, f *fixture, want ...desktop.SignInStep) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.si.log, want) {
		t.Errorf("sent %d steps, want %d", len(f.si.log), len(want))
		for _, s := range f.si.log {
			t.Logf("sent %q text %q paste %q key %q", s.Verb, s.Text.Reveal(), s.Paste.Reveal(), s.Key)
		}
	}
}

func typed(text string) desktop.SignInStep {
	return desktop.SignInStep{Verb: "/input", ID: "made-up", Text: desktop.Secret(text)}
}

func pasted(text string) desktop.SignInStep {
	return desktop.SignInStep{Verb: "/input", ID: "made-up", Paste: desktop.Secret(text)}
}

func keyed(names ...string) (out []desktop.SignInStep) {
	for _, name := range names {
		out = append(out, desktop.SignInStep{Verb: "/input", ID: "made-up", Key: name})
	}
	return out
}

func TestTheKeysOfASignInGoToTheProgram(t *testing.T) {
	const clip = "pretend-code\n0001"
	keys := func(mods ui.Modifiers, keys ...ui.Key) func(*ui.Tester) {
		return func(tt *ui.Tester) {
			for _, key := range keys {
				tt.Key(mods, key)
				tt.Frame()
			}
		}
	}
	letter := func(mods ui.Modifiers, key ui.Key, text string) func(*ui.Tester) {
		return func(tt *ui.Tester) { tt.TypeKey(mods, key, text) }
	}
	all := []ui.Key{ui.KeyEnter, ui.KeyEscape, ui.KeyTab, ui.KeyBackspace, ui.KeyDelete, ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight, ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown}
	for _, c := range []struct {
		name  string
		apple bool
		do    func(*ui.Tester)
		want  []desktop.SignInStep
	}{
		{"the named keys", false, keys(0, all...), keyed("enter", "escape", "tab", "backspace", "delete", "up", "down", "left", "right", "home", "end", "pageup", "pagedown")},
		{"Shift+Tab", false, keys(ui.Shift, ui.KeyTab), keyed("backtab")},
		{"a letter that the window uses", false, letter(0, ui.KeyM, "m"), []desktop.SignInStep{typed("m")}},
		{"the key of the list of shortcuts", false, letter(ui.Shift, ui.KeySlash, "?"), []desktop.SignInStep{typed("?")}},
		{"a space", false, letter(0, ui.KeySpace, " "), []desktop.SignInStep{typed(" ")}},
		{"a letter with AltGr", false, letter(ui.Ctrl|ui.Alt, ui.KeyQ, "@"), []desktop.SignInStep{typed("@")}},
		{"a control character in typed text", false, func(tt *ui.Tester) { tt.Type("a\x1b\x00b") }, []desktop.SignInStep{typed("ab")}},
		{"Ctrl+C", false, keys(ui.Ctrl, ui.KeyC), []desktop.SignInStep{typed("\x03")}},
		{"Ctrl+K, the search of the window", false, keys(ui.Ctrl, ui.KeyK), []desktop.SignInStep{typed("\x0b")}},
		{"Ctrl+C on Apple", true, keys(ui.Ctrl, ui.KeyC), []desktop.SignInStep{typed("\x03")}},
		{"Ctrl+V", false, keys(ui.Ctrl, ui.KeyV), []desktop.SignInStep{pasted(clip)}},
		{"Ctrl+Shift+V", false, keys(ui.Ctrl|ui.Shift, ui.KeyV), []desktop.SignInStep{pasted(clip)}},
		{"Shift+Insert", false, keys(ui.Shift, ui.KeyInsert), []desktop.SignInStep{pasted(clip)}},
		{"Cmd+V on Apple", true, keys(ui.Super, ui.KeyV), []desktop.SignInStep{pasted(clip)}},
		{"Ctrl+V on Apple", true, keys(ui.Ctrl, ui.KeyV), []desktop.SignInStep{typed("\x16")}},
		{"Paste of the menu", false, func(tt *ui.Tester) { tt.Command("paste") }, []desktop.SignInStep{pasted(clip)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := signInFixture(t)
			app, tt := signInPage(t, f)
			app.Apple = c.apple
			tt.Frame()
			tt.SetClipboard(clip)
			c.do(tt)
			tt.Frame()
			wantSteps(t, f, c.want...)
			mustFocus(t, tt, claudeScreen)
			if app.Screen != desktop.AccountsScreen || tt.HasText(sheetTitle) || tt.Clipboard() != clip {
				t.Errorf("screen %v, shortcuts shown %t, clipboard %q", app.Screen, tt.HasText(sheetTitle), tt.Clipboard())
			}
		})
	}
}

func TestFastKeysKeepTheirOrder(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want []desktop.SignInStep
	}{
		{"taken", nil, append([]desktop.SignInStep{typed("a"), typed("bcd")}, append(keyed("enter"), typed("e"))...)},
		{"refused", madeUpRefusal, []desktop.SignInStep{typed("a")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := signInFixture(t)
			app, tt := signInPage(t, f)
			posted := postLater(app)
			f.si.err = c.err
			typeIn(tt, "a")
			answered := waitPost(t, posted)
			typeIn(tt, "b")
			typeIn(tt, "cd")
			press(tt, ui.KeyEnter)
			typeIn(tt, "e")
			wantSteps(t, f, typed("a"))
			for answered(); f.count("sign-in:run") < 1+len(c.want); answered() {
				answered = waitPost(t, posted)
			}
			tt.Frame()
			wantSteps(t, f, c.want...)
			if said := tt.HasText("Your last keys may not have reached Claude: made up refusal"); said != (c.err != nil) {
				t.Errorf("says that the keys were lost: %t", said)
			}
			mustFocus(t, tt, claudeScreen)
			if c.err != nil {
				app.Post = nil
				f.si.err, f.si.log = nil, nil
				typeIn(tt, "f")
				wantSteps(t, f, typed("f"))
			}
		})
	}
}

func TestTheMouseOnASignIn(t *testing.T) {
	at := func(t *testing.T, tt *ui.Tester, line, column int) (float32, float32) {
		t.Helper()
		r, ok := tt.Find(openSignIn)
		if !ok {
			t.Fatalf("no link in %q", tt.Texts())
		}
		if box, _ := tt.Find(claudeScreen); r.Y < box.Y || r.Y+r.H > box.Y+box.H {
			t.Fatalf("the text %+v is outside its screen %+v", r, box)
		}
		return r.X + (float32(column)+0.5)*r.W/80, r.Y + 8 + float32(line-4)*17
	}
	drag := func(t *testing.T, tt *ui.Tester, l1, c1, l2, c2 int) {
		x, y := at(t, tt, l1, c1)
		tt.Press(x, y)
		x, y = at(t, tt, l2, c2)
		tt.Move(x, y)
		tt.Release(x, y)
		tt.Frame()
	}
	for _, c := range []struct {
		name   string
		do     func(t *testing.T, tt *ui.Tester)
		opened []string
		copied string
		apple  bool
	}{
		{"a click on a link", func(t *testing.T, tt *ui.Tester) { x, y := at(t, tt, 4, 3); tt.ClickAt(x, y) }, []string{signInURL}, "kept", false},
		{"a click on its last row", func(t *testing.T, tt *ui.Tester) { x, y := at(t, tt, 6, 3); tt.ClickAt(x, y) }, []string{signInURL}, "kept", false},
		{"a click beside it", func(t *testing.T, tt *ui.Tester) { x, y := at(t, tt, 2, 3); tt.ClickAt(x, y) }, nil, "kept", false},
		{"a link marked and copied", func(t *testing.T, tt *ui.Tester) {
			drag(t, tt, 4, 0, 6, 14)
			tt.Key(ui.Ctrl|ui.Shift, ui.KeyC)
		}, nil, signInURL, false},
		{"lines marked from below and copied", func(t *testing.T, tt *ui.Tester) {
			drag(t, tt, 2, 7, 0, 11)
			tt.Key(ui.Ctrl|ui.Shift, ui.KeyC)
		}, nil, "Claude Code\n\n Browser", false},
		{"the copy of the menu", func(t *testing.T, tt *ui.Tester) {
			drag(t, tt, 0, 0, 0, 6)
			tt.Command("copy")
		}, nil, "Welcome", false},
		{"a row with blanks at its end", func(t *testing.T, tt *ui.Tester) {
			drag(t, tt, 9, 1, 9, 79)
			tt.Key(ui.Ctrl|ui.Shift, ui.KeyC)
		}, nil, "Paste code here if prompted >", false},
		{"Cmd+C on Apple", func(t *testing.T, tt *ui.Tester) {
			drag(t, tt, 0, 0, 0, 6)
			tt.Key(ui.Super, ui.KeyC)
		}, nil, "Welcome", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := signInFixture(t)
			app, tt := signInPage(t, f)
			app.Apple = c.apple
			tt.Frame()
			tt.SetClipboard("kept")
			c.do(t, tt)
			tt.Frame()
			tt.Frame()
			if !slices.Equal(tt.OpenedURLs(), c.opened) || tt.Clipboard() != c.copied {
				t.Errorf("opened %q, want %q; copied %q, want %q", tt.OpenedURLs(), c.opened, tt.Clipboard(), c.copied)
			}
			wantSteps(t, f)
			mustFocus(t, tt, claudeScreen)
		})
	}
}

func TestTheMiddleClickPastesOnLinuxOnly(t *testing.T) {
	for _, linux := range []bool{true, false} {
		f := signInFixture(t)
		app, tt := signInPage(t, f)
		app.Linux = linux
		var svc ui.Services
		tt = ui.NewTester(func(c *ui.Context) { svc = c.Services(); app.View(c) }, windowWidth, windowHeight)
		tt.SetClipboard("pretend-code")
		desktop.MiddleClickSignIn(app, svc)
		tt.Frame()
		if linux {
			wantSteps(t, f, pasted("pretend-code"))
		} else {
			wantSteps(t, f)
		}
	}
}

func TestTheFocusLeavesASignInByF6(t *testing.T) {
	f := signInFixture(t)
	app, tt := signInPage(t, f)
	mustText(t, tt, "Your keys go to Claude. F6 moves the focus out of the screen.")
	press(tt, ui.KeyF6)
	tt.Frame()
	mustFocus(t, tt, openSignIn)
	mustText(t, tt, "F6 moves the focus into the screen.")
	press(tt, ui.KeyEnter)
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{signInURL}) {
		t.Errorf("Enter on the link opened %q", got)
	}
	press(tt, ui.KeyTab)
	mustFocus(t, tt, "Cancel sign-in")
	press(tt, ui.KeyM)
	tt.Frame()
	mustFocus(t, tt, "Cancel sign-in")
	wantSteps(t, f)
	press(tt, ui.KeyF6)
	tt.Frame()
	mustFocus(t, tt, claudeScreen)
	app.Show(desktop.TasksScreen)
	tt.Frame()
	typeIn(tt, "x")
	app.Show(desktop.AccountsScreen)
	tt.Frame()
	tt.Frame()
	mustFocus(t, tt, claudeScreen)
	wantSteps(t, f)
}

func TestTheEndOfASignIn(t *testing.T) {
	stop := desktop.SignInStep{Verb: "/stop", ID: "made-up"}
	again := desktop.SignInStep{Harness: "claude", Account: "studio"}
	gone := &desktop.APIError{Status: http.StatusNotFound, Message: "made up: not open"}
	for _, c := range []struct {
		name  string
		given func(now *desktop.SignIn)
		err   error
		text  string
		focus string
		press string
		sent  desktop.SignInStep
		after string
		stays bool
	}{
		{"cancelled", func(*desktop.SignIn) {}, nil, "signing in", claudeScreen, "Cancel sign-in", stop, listOfLogins, false},
		{"cancelled, closed already", func(*desktop.SignIn) {}, gone, "signing in", claudeScreen, "Cancel sign-in", stop, listOfLogins, false},
		{"cancelled, refused", func(*desktop.SignIn) {}, madeUpRefusal, "signing in", claudeScreen, "Cancel sign-in", stop,
			"The sign-in could not be closed: made up refusal", true},
		{"signed in, still open", func(s *desktop.SignIn) { s.SignedIn = true }, nil,
			"claude (studio) is signed in. Answer what Claude still asks, or press Finish.", claudeScreen, "Finish", stop, listOfLogins, false},
		{"signed in", func(s *desktop.SignIn) { s.SignedIn, s.Running = true, false }, nil, "claude (studio) is signed in.", "Finish", "Finish", stop, listOfLogins, false},
		{"not signed in", func(s *desktop.SignIn) {
			s.Running, s.Why = false, "the program ended with exit status 1"
		}, nil,
			"The sign-in of claude (studio) did not finish: the program ended with exit status 1.", claudeScreen, "Close", stop, listOfLogins, false},
		{"not signed in, tried again", func(s *desktop.SignIn) { s.Running, s.Why = false, "made up" }, nil,
			"The sign-in of claude (studio) did not finish: made up.", claudeScreen, "Try again", again, "Cancel sign-in", true},
		{"not signed in, tried again in vain", func(s *desktop.SignIn) { s.Running, s.Why = false, "made up" }, madeUpRefusal,
			"The sign-in of claude (studio) did not finish: made up.", claudeScreen, "Try again", again, "made up refusal", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := signInFixture(t)
			app, tt := signInPage(t, f)
			poll := pollLogins(app)
			f.mu.Lock()
			c.given(f.si.now)
			f.si.now.Revision++
			f.mu.Unlock()
			poll()
			tt.Frame()
			tt.Frame()
			mustText(t, tt, c.text, c.press)
			mustFocus(t, tt, c.focus)
			f.mu.Lock()
			f.si.err = c.err
			if c.err == error(gone) {
				f.si.now = nil
			}
			f.mu.Unlock()
			step(t, tt, c.press)
			tt.Frame()
			wantSteps(t, f, c.sent)
			_, listed := tt.Find(listOfLogins)
			_, after := tt.Find(c.after)
			if listed == c.stays || !after && !tt.HasText(c.after) {
				t.Errorf("after %q the list is shown: %t, want %q in %q", c.press, listed, c.after, tt.Texts())
			}
			if !c.stays {
				mustFocus(t, tt, moreStudio)
			}
		})
	}
}

func endSignIn(f *fixture, signedIn bool, account string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := *f.si.now
	now.Running, now.SignedIn, now.Account = false, signedIn, account
	if !signedIn {
		now.Why = "the program ended with exit status 1"
	}
	now.Revision++
	f.si.now = &now
}

func TestTheFocusWhenTheProgramEnds(t *testing.T) {
	for _, c := range []struct {
		name     string
		signedIn bool
		first    []ui.Key
		focus    string
		then     []ui.Key
		next     string
	}{
		{"signed in", true, nil, "Finish", []ui.Key{ui.KeyF6}, openSignIn},
		{"signed in, from a link", true, []ui.Key{ui.KeyF6}, "Finish", []ui.Key{ui.KeyF6}, openSignIn},
		{"not signed in, an Enter too late", false, nil, claudeScreen, []ui.Key{ui.KeyEnter, ui.KeySpace}, claudeScreen},
		{"not signed in, from a link", false, []ui.Key{ui.KeyF6}, claudeScreen, []ui.Key{ui.KeyEnter}, claudeScreen},
		{"signed in, a letter too late", true, nil, "Finish", []ui.Key{ui.KeyM}, "Finish"},
		{"not signed in, a letter too late", false, nil, claudeScreen, []ui.Key{ui.KeyM}, claudeScreen},
		{"not signed in, on by F6", false, nil, claudeScreen, []ui.Key{ui.KeyF6}, openSignIn},
		{"not signed in, on by Tab", false, nil, claudeScreen, []ui.Key{ui.KeyTab, ui.KeyTab}, "Try again"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := signInFixture(t)
			app, tt := signInPage(t, f)
			keys := func(keys []ui.Key) {
				for _, key := range keys {
					press(tt, key)
					tt.Frame()
				}
			}
			keys(c.first)
			endSignIn(f, c.signedIn, "studio")
			tt.Announcements()
			pollLogins(app)()
			tt.Frame()
			tt.Frame()
			mustFocus(t, tt, c.focus)
			said, want := strings.Join(tt.Announcements(), " "), "Your keys no longer go to Claude. Tab moves on to the buttons."
			if strings.Contains(said, want) == c.signedIn || !c.signedIn && !tt.HasText(want) {
				t.Errorf("said %q", said)
			}
			keys(c.then)
			mustFocus(t, tt, c.next)
			wantSteps(t, f)
			if got := tt.OpenedURLs(); len(got) > 0 {
				t.Errorf("opened %q", got)
			}
		})
	}
}

func TestTheButtonsOfASignInStayInTheirPlace(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {desktop.MinWindowWidth, desktop.MinWindowHeight}, {720, 760}, {900, 760}, {1020, 760}} {
		accounts := []string{"studio", longLogin}
		if size[0] == 900 {
			accounts = accounts[:1]
		}
		for _, account := range accounts {
			for _, signedIn := range []bool{true, false} {
				t.Run(fmt.Sprint(size, account, signedIn), func(t *testing.T) {
					f := signInFixture(t)
					app := newApp(t, f)
					tt := sized(t, app, size[0], size[1], false)
					app.Show(desktop.AccountsScreen)
					tt.Frame()
					now := signInRunning(signInText, 9, 31)
					now.Account = account
					f.si.now = &now
					desktop.ShowSignIn(app, now)
					tt.Frame()
					tt.Frame()
					was, found := tt.Find("Cancel sign-in")
					endSignIn(f, signedIn, account)
					pollLogins(app)()
					tt.Frame()
					tt.Frame()
					is, ended := tt.Find(map[bool]string{true: "Finish", false: "Close"}[signedIn])
					if !found || !ended || was != is {
						t.Errorf("the button went from %+v to %+v", was, is)
					}
					if again, ok := tt.Find("Try again"); ok == signedIn || ok && again.X+again.W > was.X {
						t.Errorf("Try again is at %+v, over %+v", again, was)
					}
				})
			}
		}
	}
}

func TestTheLastScreenIsForgotten(t *testing.T) {
	for _, c := range []struct {
		page   desktop.Screen
		onLink bool
	}{{desktop.AccountsScreen, false}, {desktop.AccountsScreen, true}, {desktop.TasksScreen, false}} {
		t.Run(fmt.Sprint(c.page, c.onLink), func(t *testing.T) {
			f := signInFixture(t)
			app, tt := signInPage(t, f)
			clock := newFakeClock()
			app.Clock = clock
			app.StartRefresh()
			endSignIn(f, false, "studio")
			clock.Advance(desktop.FocusedRefresh)
			tt.Frame()
			mustText(t, tt, "Welcome to Claude Code", openSignIn)
			app.Show(c.page)
			tt.Frame()
			tt.Frame()
			focus := claudeScreen
			if c.onLink {
				press(tt, ui.KeyF6)
				tt.Frame()
				mustFocus(t, tt, openSignIn)
				focus = "Try again"
			}
			for range 3 {
				clock.Advance(30 * time.Second)
				tt.Frame()
			}
			if c.page == desktop.AccountsScreen {
				tt.Frame()
				mustFocus(t, tt, focus)
			}
			if got := desktop.ScreenOfSignIn(app); got != "" {
				t.Errorf("the window holds %d bytes of the screen", len(got))
			}
			app.Show(desktop.AccountsScreen)
			tt.Frame()
			tt.Frame()
			mustText(t, tt, "The sign-in of claude (studio) did not finish: the program ended with exit status 1.", "Try again")
			if _, ok := tt.Find(openSignIn); ok || tt.HasText("Welcome to Claude Code") {
				t.Errorf("the page still shows the screen: %q", tt.Texts())
			}
		})
	}
}

func TestASignInIsNotForgottenForAnEarlierOne(t *testing.T) {
	app, _ := signInPage(t, signInFixture(t))
	clock := newFakeClock()
	app.Clock = clock
	now := signInRunning(signInText, 9, 31)
	now.Running = false
	for _, c := range []struct {
		id   string
		wait time.Duration
		kept bool
	}{{"first", 40 * time.Second, true}, {"second", 40 * time.Second, true}, {"second", 40 * time.Second, false}} {
		if now.ID != c.id {
			now.ID = c.id
			desktop.EndSignIn(app, now)
		}
		clock.Advance(c.wait)
		if kept := desktop.ScreenOfSignIn(app) != ""; kept != c.kept {
			t.Errorf("the screen of the %s is kept: %t, want %t", c.id, kept, c.kept)
		}
	}
}

func TestALinkEndsBeforeTheTextBelowIt(t *testing.T) {
	full := "https://sign-in.example/" + strings.Repeat("a1", 28)
	for _, c := range []struct{ name, next, want string }{
		{"a sentence", "Paste code here", full},
		{"an indented sentence", "  Paste code here", full},
		{"the rest of the link", "e&state=pretend", full + "e&state=pretend"},
		{"the rest of the link in letters", "pretend", full + "pretend"},
		{"the rest of the link before a word", "e&state=pretend to go on", full + "e&state=pretend"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := signInFixture(t)
			app, tt := signInPage(t, f)
			now := signInRunning(full+"\n"+c.next, 0, 0)
			now.Revision = 2
			f.si.now = &now
			pollLogins(app)()
			tt.Frame()
			step(t, tt, openSignIn)
			if got := tt.OpenedURLs(); !slices.Equal(got, []string{c.want}) {
				t.Errorf("opened %q, want %q", got, c.want)
			}
		})
	}
}

func TestASignInStartsFromTheAccountsPage(t *testing.T) {
	const refusedRow = "made up refusal"
	studio, work := desktop.SignInStep{Harness: "claude", Account: "studio"}, desktop.SignInStep{Harness: "codex", Account: "work"}
	for _, c := range []struct {
		name   string
		err    error
		do     func(t *testing.T, app *desktop.App, tt *ui.Tester)
		sent   []desktop.SignInStep
		text   string
		focus  string
		absent string
	}{
		{"the button", nil, func(t *testing.T, _ *desktop.App, tt *ui.Tester) { step(t, tt, signInStudio) },
			[]desktop.SignInStep{studio}, signInStudio, claudeScreen, listOfLogins},
		{"the menu of an account that looks signed in", nil, func(t *testing.T, _ *desktop.App, tt *ui.Tester) {
			step(t, tt, "More for codex (work)", "Sign in again")
		}, []desktop.SignInStep{work}, "Sign in to codex (work)", "Codex's sign-in screen", listOfLogins},
		{"a new account", nil, func(t *testing.T, _ *desktop.App, tt *ui.Tester) {
			step(t, tt, "Add account")
			tt.Frame()
			typeIn(tt, "desk")
			step(t, tt, "Add and sign in")
		}, []desktop.SignInStep{{Harness: "claude", Account: "desk"}}, "Sign in to claude (desk)", claudeScreen, listOfLogins},
		{"refused", madeUpRefusal, func(t *testing.T, _ *desktop.App, tt *ui.Tester) { step(t, tt, signInStudio) },
			[]desktop.SignInStep{studio}, refusedRow, signInStudio, claudeScreen},
		{"refused after the person left the page", madeUpRefusal, func(t *testing.T, app *desktop.App, tt *ui.Tester) {
			posted := postLater(app)
			step(t, tt, signInStudio)
			answered := waitPost(t, posted)
			app.Post = nil
			app.Show(desktop.TasksScreen)
			answered()
		}, []desktop.SignInStep{studio}, refusedRow, "", claudeScreen},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := signInFixture(t)
			f.si.err = c.err
			app, tt := loginsPage(t, f)
			c.do(t, app, tt)
			tt.Frame()
			tt.Frame()
			wantSteps(t, f, c.sent...)
			mustText(t, tt, c.text)
			if _, ok := tt.Find(c.absent); ok {
				t.Errorf("shows %q", c.absent)
			}
			if c.focus != "" {
				mustFocus(t, tt, c.focus)
			}
		})
	}
	t.Run("a board without the sign-in", func(t *testing.T) {
		_, tt := loginsPage(t, loginsFixture(t))
		mustNotText(t, tt, "Sign in")
		step(t, tt, "More for codex (work)")
		mustNotText(t, tt, "Sign in again")
	})
}

func TestAnOpenSignInIsFoundAndFollowed(t *testing.T) {
	later := func(rev int64, screen string) *desktop.SignIn {
		now := signInRunning(screen, 0, 0)
		now.Revision = rev
		return &now
	}
	f := signInFixture(t)
	f.si.now = later(5, "the fifth screen")
	app, tt := loginsPage(t, f)
	tt.Frame()
	mustText(t, tt, "the fifth screen")
	mustFocus(t, tt, claudeScreen)
	poll := pollLogins(app)
	for _, c := range []struct {
		now     *desktop.SignIn
		readErr error
		want    string
		gone    string
	}{
		{later(6, "the sixth screen"), nil, "the sixth screen", "the fifth screen"},
		{later(4, "the fourth screen"), nil, "the sixth screen", "the fourth screen"},
		{later(7, ""), errors.New("made up: no route"), "The screen could not be read: made up: no route", "the fifth screen"},
		{later(7, "the seventh screen"), nil, "the seventh screen", "could not be read"},
		{nil, nil, "The sign-in of claude (studio) did not finish: the Board restarted, or another window closed the sign-in.", "signing in"},
	} {
		f.mu.Lock()
		f.si.now, f.si.readErr = c.now, c.readErr
		f.mu.Unlock()
		poll()
		tt.Frame()
		mustText(t, tt, c.want)
		mustNotText(t, tt, c.gone)
	}
	mustFocus(t, tt, claudeScreen)
	wantSteps(t, f)
}

func TestTheRestOfACodeStaysOnASignInThatIsLost(t *testing.T) {
	another := signInRunning("the screen of another sign-in", 0, 0)
	another.ID = "made-up-later"
	for _, width := range []int{windowWidth, 480} {
		for name, now := range map[string]*desktop.SignIn{"the board restarted": nil, "another window started one": &another} {
			t.Run(fmt.Sprintf("%s at %d", name, width), func(t *testing.T) {
				f := signInFixture(t)
				app, tt := signInPage(t, f)
				tt.SetSize(width, windowHeight)
				app.DraftDir = t.TempDir()
				poll := pollLogins(app)
				posted := postLater(app)
				typeIn(tt, "c")
				answered := waitPost(t, posted)
				typeIn(tt, "o")
				wantSteps(t, f, typed("c"))
				later := app.Post
				app.Post = nil
				f.mu.Lock()
				f.si.now, f.si.log = now, nil
				f.mu.Unlock()
				poll()
				app.Post = later
				answered()
				app.Post = nil
				tt.Frame()
				mustText(t, tt, "the Board restarted, or another window closed the sign-in")
				typeIn(tt, "m-rest")
				poll()
				press(tt, ui.KeyM)
				typeIn(tt, "m-more")
				tt.Frame()
				mustFocus(t, tt, claudeScreen)
				mustText(t, tt, "the Board restarted, or another window closed the sign-in")
				wantSteps(t, f)
				if left, err := os.ReadDir(app.DraftDir); app.Draft != "" || err != nil || len(left) != 0 {
					t.Errorf("a draft of %d letters, %d files, %v", len(app.Draft), len(left), err)
				}
				f.mu.Lock()
				f.si.now, f.si.err = nil, &desktop.APIError{Status: http.StatusNotFound, Message: "made up: not open"}
				f.mu.Unlock()
				step(t, tt, "Close")
				tt.Frame()
				mustText(t, tt, listOfLogins)
			})
		}
	}
}

func TestTheScreenOfASignInIsReadAgainAfterEachAnswer(t *testing.T) {
	f := signInFixture(t)
	now := signInRunning("first", 0, 0)
	f.si.now = &now
	app := newApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, false)
	posted := postLater(app)
	app.Show(desktop.AccountsScreen)
	for _, text := range []string{"first", "second", "third"} {
		f.mu.Lock()
		next := signInRunning(text, 0, 0)
		next.Revision = f.si.now.Revision + 1
		f.si.now = &next
		f.mu.Unlock()
		postedUntil(t, tt, posted, text)
	}
}

func TestALateAnswerOfAnotherFleetOpensNoSignIn(t *testing.T) {
	f := signInFixture(t)
	app, tt := loginsPage(t, f)
	posted := postLater(app)
	step(t, tt, signInStudio)
	answered := waitPost(t, posted)
	app.Post = nil
	f.si.now = nil
	app.SelectFleet(secondID)
	app.Show(desktop.AccountsScreen)
	answered()
	tt.Frame()
	if _, ok := tt.Find(claudeScreen); ok || !tt.HasText(listOfLogins) {
		t.Errorf("the sign-in of the first fleet is shown in %q", tt.Texts())
	}
}

func TestNothingOfASignInIsKept(t *testing.T) {
	const word, code, secret = "pretend-typed", "pretend-pasted", "pretend-on-screen"
	f := signInFixture(t)
	app, tt := signInPage(t, f)
	app.DraftDir = t.TempDir()
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	tt.Announcements()
	now := signInRunning(secret+" \x1b]0;"+secret+"\x07", 0, 0)
	now.Revision = 2
	f.si.now = &now
	f.si.err = madeUpRefusal
	typeIn(tt, word)
	f.si.err = nil
	tt.SetClipboard(code)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	mustText(t, tt, secret)
	wantSteps(t, f, typed(word), pasted(code))
	said := strings.Join(tt.Announcements(), " ")
	for _, v := range []any{f.si.log, now, app} {
		if _, isApp := v.(*desktop.App); !isApp {
			said += fmt.Sprintf(" %v %+v %#v", v, v, v)
		}
		if raw, err := json.Marshal(v); err == nil {
			said += string(raw)
		}
	}
	step(t, tt, "Cancel sign-in")
	tt.Frame()
	said += logged.String() + strings.Join(tt.Texts(), " ")
	err := filepath.WalkDir(app.DraftDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		said += string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{word, code, secret} {
		if strings.Contains(said, v) {
			t.Errorf("%q is kept or said", v)
		}
	}
}

func TestTheTextOfAProgramIsOnlyText(t *testing.T) {
	f := signInFixture(t)
	app, tt := signInPage(t, f)
	now := signInRunning("a\x1b]8;;https://hidden.example\x07b\x1b[2J\x1b[31mred\x1b[0m\x00\x07\nhttp://plain.example/x\njavascript:alert(1)\nhttps://user@other.example/x\n(https://good.example/x).  \nx\x1b[", 0, 0)
	now.Revision = 2
	f.si.now = &now
	pollLogins(app)()
	tt.Frame()
	for _, text := range tt.Texts() {
		if strings.ContainsAny(text, "\x1b\x07\x00") {
			t.Errorf("a control character is in %q", text)
		}
	}
	for host, want := range map[string]bool{"hidden.example": false, "plain.example": false, "other.example": false, "user@other.example": false, "good.example": true} {
		if _, ok := tt.Find("Open " + host); ok != want {
			t.Errorf("a link to %s: %t, want %t", host, ok, want)
		}
	}
	step(t, tt, "Open good.example")
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{"https://good.example/x"}) {
		t.Errorf("opened %q", got)
	}
}

func TestHTTPClientSignsIn(t *testing.T) {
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
		sent = append(sent, strings.TrimSpace(r.Method+" "+strings.TrimPrefix(r.URL.RequestURI(), "/"+fleetID+"/api/v1")+" "+string(body)))
		io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`"},"data":{"sign_in":{"id":"made-up","running":true,"screen":"text","cursor":{"line":2,"column":3},"revision":7}}}`)
	}))
	defer srv.Close()
	c, limits := goldenClient(t, srv.URL), deadlineRecorder{}
	c.HTTP = &http.Client{Timeout: time.Minute, Transport: limits}
	check := func(got *desktop.SignIn, err error) {
		t.Helper()
		if err != nil || got == nil || got.ID != "made-up" || got.Screen.Reveal() != "text" || *got.Cursor != (desktop.SignInCursor{Line: 2, Column: 3}) || got.Revision != 7 {
			t.Errorf("answered %+v, %v", got, err)
		}
	}
	for range 2 {
		check(c.SignIn(t.Context(), fleetID, 6))
	}
	steps := append([]desktop.SignInStep{{Harness: "codex", Account: "work"}, {Harness: "codex", Account: "work", Machine: "attic"}, typed("a"), pasted("b"), {Verb: "/stop", ID: "made-up"}}, keyed("enter")...)
	for _, s := range steps {
		check(c.SignInRun(t.Context(), fleetID, s))
	}
	want := []string{
		`GET /accounts/sign-in?after=6`, `GET /accounts/sign-in?after=6`,
		`POST /accounts/sign-in {"account":"work","harness":"codex"}`,
		`POST /accounts/sign-in {"account":"work","harness":"codex","machine":"attic"}`,
		`POST /accounts/sign-in/input {"id":"made-up","text":"a"}`,
		`POST /accounts/sign-in/input {"id":"made-up","paste":"b"}`,
		`POST /accounts/sign-in/stop {"id":"made-up"}`,
		`POST /accounts/sign-in/input {"id":"made-up","key":"enter"}`,
	}
	for path := range limits {
		if strings.Contains(path, "sign-in") {
			t.Errorf("%s is held to the client's own limit", path)
		}
	}
	c.Paired = true
	_, readErr := c.SignIn(t.Context(), fleetID, 0)
	_, runErr := c.SignInRun(t.Context(), fleetID, typed("a"))
	for _, err := range []error{readErr, runErr} {
		if err == nil || !strings.Contains(err.Error(), "a paired Companion cannot see or change the accounts") {
			t.Errorf("a paired client answered %v", err)
		}
	}
	if !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q", sent, want)
	}
}

func TestScenesSignIn(t *testing.T) {
	done := signInRunning("\x1b[1mWelcome to Claude Code\x1b[0m\n\n \x1b[32mLogin successful.\x1b[0m Press Enter to continue", 2, 43)
	done.SignedIn = true
	ended := signInRunning("\x1b[1mWelcome to Claude Code\x1b[0m\n\n \x1b[31mThe code was not accepted.\x1b[0m", 0, 0)
	ended.Running, ended.Why, ended.Cursor, ended.Account = false, "the program ended with exit status 1", nil, longLogin
	code := signInRunning("Follow these steps to sign in with a device code:\n\n1. Open this link in your browser\n   \x1b[94mhttps://sign-in.example/codex/device\x1b[0m\n\n2. Enter this one-time code \x1b[90m(expires in 15 minutes)\x1b[0m\n   \x1b[94mPRET-END01\x1b[0m", 7, 13)
	code.Harness, code.Account, code.Machine = "codex", "studio", "attic"
	far := signInRunning(signInText, 9, 31)
	far.Account, far.Machine = longLogin, strings.Repeat("loft-", 12)+"pc"
	for _, s := range []struct {
		name string
		now  desktop.SignIn
		do   func(tt *ui.Tester)
	}{
		{"241-sign-in-question", signInRunning(signInQuestion, 8, 1), nil},
		{"242-sign-in-link", signInRunning(signInText, 9, 31), nil},
		{"243-sign-in-link-focused", signInRunning(signInText, 9, 31), func(tt *ui.Tester) { tt.Key(0, ui.KeyF6) }},
		{"244-sign-in-code", signInRunning(signInText+"pretend-code-0001", 9, 48), nil},
		{"245-sign-in-done", done, nil},
		{"246-sign-in-ended", ended, nil},
		{"253-sign-in-machine-code", code, nil},
		{"254-sign-in-machine-long", far, nil},
	} {
		for _, size := range [][2]int{{windowWidth, windowHeight}, {desktop.MinWindowWidth, desktop.MinWindowHeight}, {720, 760}} {
			if size[0] != windowWidth && !slices.Contains([]string{"241-sign-in-question", "246-sign-in-ended", "254-sign-in-machine-long"}, s.name) {
				continue
			}
			for _, dark := range []bool{false, true} {
				name := strings.Join([]string{s.name, map[int]string{windowWidth: "1100x760", desktop.MinWindowWidth: "860x480", 720: "720x760"}[size[0]], theme(dark)}, "-")
				t.Run(name, func(t *testing.T) {
					app := newApp(t, loginsFixture(t))
					tt := sized(t, app, size[0], size[1], dark)
					app.Show(desktop.AccountsScreen)
					tt.Frame()
					desktop.ShowSignIn(app, s.now)
					tt.Frame()
					tt.Frame()
					if s.do != nil {
						s.do(tt)
						tt.Frame()
						tt.Frame()
					}
					shotSized(t, tt, name, size[0], size[1])
				})
			}
		}
	}
}
