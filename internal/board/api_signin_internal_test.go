package board

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
)

type quietTerminal struct {
	SignInTerminal
	frames chan luvus.Frame
	ended  chan error
	once   sync.Once
	closed chan struct{}
}

func (q *quietTerminal) Next() (luvus.Frame, error) {
	select {
	case f := <-q.frames:
		return f, nil
	case err := <-q.ended:
		return luvus.Frame{}, err
	case <-q.closed:
		return luvus.Frame{}, errors.New("closed")
	}
}

func (q *quietTerminal) Close() error {
	q.once.Do(func() { close(q.closed) })
	return nil
}

func TestASignInEndsByItself(t *testing.T) {
	code := func(n int) error { return luvus.Exit{Code: &n} }
	for _, c := range []struct {
		name     string
		lives    time.Duration
		signed   time.Duration
		ends     error
		window   bool
		why      string
		signedIn bool
		first    []string
		asks     int
		answers  time.Duration
		ended    string
	}{
		{name: "no window", lives: 2 * time.Minute, signed: -1, why: "no window"},
		{name: "a window that stays", lives: 15 * time.Minute, signed: -1, window: true, why: "15 minutes"},
		{name: "a window that stays after the sign-in", lives: 15 * time.Minute, signed: time.Minute, window: true, why: "15 minutes", signedIn: true},
		{name: "the program ends and no window is left", lives: 2 * time.Minute, signed: 0, ends: code(0), why: "no window", signedIn: true},
		{name: "a second sign-in that fails", lives: 2 * time.Minute, signed: 0, ends: code(1), why: "no window"},
		{name: "a first sign-in that the status does not show", lives: 2 * time.Minute, signed: -1, ends: code(0), why: "no window"},
		{name: "the program is ended from outside", lives: 2 * time.Minute, signed: 0, ends: luvus.Exit{}, why: "no window"},
		{name: "one slow answer about an account that was signed in", lives: 2 * time.Minute, signed: 0, why: "no window", first: []string{"unknown"}, asks: 1},
		{name: "one slow answer and a sign-in that fails", lives: 2 * time.Minute, signed: 0, ends: code(1), why: "no window", first: []string{"unknown"}, asks: 1},
		{name: "one slow answer and a sign-in that ends well", lives: 2 * time.Minute, signed: 0, ends: code(0), why: "no window", signedIn: true, first: []string{"unknown"}, asks: 2},
		{name: "a status command that hangs later", lives: 2 * time.Minute, signed: 0, why: "no window", first: []string{loginSignedOut, "unknown"}, asks: 2},
		{name: "signed in with the first questions open", lives: 15 * time.Minute, signed: 0, window: true, why: "15 minutes", answers: -1},
		{name: "the first questions answered after the login", lives: 15 * time.Minute, signed: 0, window: true, why: "15 minutes", answers: time.Minute, signedIn: true},
		{name: "the program ends with the first questions open", lives: 2 * time.Minute, signed: 0, ends: code(0), why: "no window", answers: -1, ended: "first questions"},
	} {
		t.Run(c.name, func(t *testing.T) {
			folder := t.TempDir()
			answer := func() {
				if err := os.WriteFile(filepath.Join(folder, ".claude.json"), []byte(`{"hasCompletedOnboarding":true}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if c.answers == 0 {
				answer()
			}
			synctest.Test(t, func(t *testing.T) {
				start, asked := time.Now(), 0
				b := &Board{o: Options{Logins: func(context.Context, []harness.Account) []LoginState {
					if asked++; asked <= len(c.first) {
						return []LoginState{{State: c.first[asked-1]}}
					}
					if c.signed >= 0 && time.Since(start) >= c.signed {
						return []LoginState{{State: loginSignedIn}}
					}
					return []LoginState{{State: "not signed in"}}
				}}}
				term := &quietTerminal{frames: make(chan luvus.Frame), ended: make(chan error, 1), closed: make(chan struct{})}
				s := b.startSignIn(harness.Account{Harness: "claude", Name: "work", Folder: folder}, "id", term, func() {})
				term.frames <- luvus.Frame{Text: "secret"}
				synctest.Wait()
				if c.ends != nil {
					term.ended <- c.ends
					synctest.Wait()
					if now, _ := s.read(); now.Running || now.Screen != "secret" || now.Why == "" || now.SignedIn != c.signedIn {
						t.Fatalf("after the end of the program: running %t, signed in %t, why %q", now.Running, now.SignedIn, now.Why)
					} else if !strings.Contains(now.Why, c.ended) {
						t.Fatalf("after the end of the program: why %q, want %q", now.Why, c.ended)
					}
				}
				if c.answers > 0 {
					for time.Since(start) < c.answers {
						s.present()
						time.Sleep(time.Second)
					}
					if now, _ := s.read(); now.SignedIn {
						t.Fatal("signed in before the first questions were answered")
					}
					answer()
				}
				for time.Since(start) < c.lives-time.Second {
					if c.window {
						s.present()
					}
					time.Sleep(time.Second)
				}
				select {
				case <-term.closed:
					t.Fatalf("closed after %v", time.Since(start))
				default:
				}
				time.Sleep(2 * time.Second)
				synctest.Wait()
				select {
				case <-term.closed:
				default:
					t.Fatalf("still open after %v", time.Since(start))
				}
				if c.asks > 0 && asked != c.asks {
					t.Errorf("the status command ran %d times, want %d", asked, c.asks)
				}
				now, _ := s.read()
				if now.Running || now.Screen != "" || now.Cursor != nil || !strings.Contains(now.Why, c.why) || now.SignedIn != c.signedIn {
					t.Fatalf("at the end: running %t, screen %q, signed in %t, why %q", now.Running, string(now.Screen), now.SignedIn, now.Why)
				}
			})
		})
	}
}

func TestAPrintedSignInHidesItsTexts(t *testing.T) {
	const mark = "M4RK"
	for _, v := range []any{APISignIn{Screen: mark}, APISignIns{&APISignIn{Screen: mark}}.SignIn, apiSignInBody{Text: mark, Paste: mark}, hiddenText(mark),
		machineSignInScreen{APISignIn: APISignIn{Screen: mark}}, machineSignInStep{apiSignInBody: apiSignInBody{Text: mark, Paste: mark}}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
			if out := fmt.Sprintf(verb, v); strings.Contains(out, mark) || strings.Contains(out, fmt.Sprintf("%x", mark)) {
				t.Errorf("%s of %T shows the text", verb, v)
			}
		}
	}
}

func FuzzSignInScreen(f *testing.F) {
	f.Add("\x1b[1;31mred\x1b[0m\nnext", 8, 1)
	f.Add("a\x1b]8;;https://example.com\x07b\x1b]8;;\x07c", 0, 0)
	f.Add("a\x1b]52;c;AAAA\x1b\\b\x1b[2Jc\x1b[?25ld\x1bPq\x1b\\e\x1bcf", 3, 0)
	f.Add("\x1b", 1, 0)
	f.Add("\u202eevil\u2066\u200b\x9b31m\r\t\x00\xff", 99, 0)
	f.Fuzz(func(t *testing.T, text string, offset, padding int) {
		got, at := signInScreen(luvus.Frame{Text: text, Cursor: &luvus.Cursor{Offset: offset, Padding: padding}})
		plain := func(rest string) (out string) {
			for rest != "" {
				if sgr := signInColour.FindString(rest); sgr != "" {
					rest = rest[len(sgr):]
					continue
				}
				r, size := utf8.DecodeRuneInString(rest)
				if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf)) {
					t.Fatalf("%q lets %U through", text, r)
				}
				out += string(r)
				rest = rest[size:]
			}
			return out
		}
		plain(string(got))
		if !utf8.ValidString(text) {
			return
		}
		count, before, rest := 0, "", text
		for rest != "" {
			if esc := signInEscape.FindString(rest); esc != "" {
				rest = rest[len(esc):]
				continue
			}
			_, size := utf8.DecodeRuneInString(rest)
			if count < offset {
				before += rest[:size]
			}
			count, rest = count+1, rest[size:]
		}
		if offset > count {
			if at != nil {
				t.Fatalf("the cursor at %d of the %d characters of %q is %+v", offset, count, text, *at)
			}
			return
		}
		shown, _ := signInScreen(luvus.Frame{Text: before})
		lines := strings.Split(plain(string(shown)), "\n")
		if want := (SignInCursor{len(lines) - 1, len([]rune(lines[len(lines)-1])) + max(padding, 0)}); at == nil || *at != want {
			t.Fatalf("the cursor at %d of %q is %+v, want %+v", offset, text, at, want)
		}
	})
}
