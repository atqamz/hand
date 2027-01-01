package board

import (
	"context"
	"errors"
	"fmt"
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
	}{
		{name: "no window", lives: 2 * time.Minute, signed: -1, why: "no window"},
		{name: "a window that stays", lives: 15 * time.Minute, signed: -1, window: true, why: "15 minutes"},
		{name: "a window that stays after the sign-in", lives: 15 * time.Minute, signed: time.Minute, window: true, why: "15 minutes", signedIn: true},
		{name: "the program ends and no window is left", lives: 2 * time.Minute, signed: 0, ends: code(0), why: "no window", signedIn: true},
		{name: "a second sign-in that fails", lives: 2 * time.Minute, signed: 0, ends: code(1), why: "no window"},
		{name: "a first sign-in that the status does not show", lives: 2 * time.Minute, signed: -1, ends: code(0), why: "no window"},
		{name: "the program is ended from outside", lives: 2 * time.Minute, signed: 0, ends: luvus.Exit{}, why: "no window"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				b := &Board{o: Options{Logins: func(context.Context, []harness.Account) []LoginState {
					if c.signed >= 0 && time.Since(start) >= c.signed {
						return []LoginState{{State: loginSignedIn}}
					}
					return []LoginState{{State: "not signed in"}}
				}}}
				term := &quietTerminal{frames: make(chan luvus.Frame), ended: make(chan error, 1), closed: make(chan struct{})}
				s := b.startSignIn(harness.Account{Harness: "claude", Name: "work"}, "id", term)
				term.frames <- luvus.Frame{Text: "secret"}
				synctest.Wait()
				if c.ends != nil {
					term.ended <- c.ends
					synctest.Wait()
					if now, _ := s.read(); now.Running || now.Screen != "secret" || now.Why == "" || now.SignedIn != c.signedIn {
						t.Fatalf("after the end of the program: running %t, signed in %t, why %q", now.Running, now.SignedIn, now.Why)
					}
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
	for _, v := range []any{APISignIn{Screen: mark}, APISignIns{&APISignIn{Screen: mark}}.SignIn, apiSignInBody{Text: mark, Paste: mark}, hiddenText(mark)} {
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
		rest := string(got)
		var plain strings.Builder
		for rest != "" {
			if sgr := signInColour.FindString(rest); sgr != "" {
				rest = rest[len(sgr):]
				continue
			}
			r, size := utf8.DecodeRuneInString(rest)
			if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf)) {
				t.Fatalf("%q lets %U through", text, r)
			}
			plain.WriteRune(r)
			rest = rest[size:]
		}
		if at == nil {
			if offset <= len(text) {
				t.Fatalf("the cursor at %d of %q is lost", offset, text)
			}
			return
		}
		lines := strings.Split(plain.String(), "\n")
		if at.Line >= len(lines) || at.Column-max(padding, 0) > len([]rune(lines[at.Line])) {
			t.Fatalf("the cursor %+v is outside of %q", *at, plain.String())
		}
	})
}
