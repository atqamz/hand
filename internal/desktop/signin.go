package desktop

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"
)

type SignIn struct {
	ID       string        `json:"id"`
	Machine  string        `json:"machine"`
	Harness  string        `json:"harness"`
	Account  string        `json:"account"`
	Running  bool          `json:"running"`
	SignedIn bool          `json:"signed_in"`
	Why      string        `json:"why"`
	Screen   Secret        `json:"screen"`
	Cursor   *SignInCursor `json:"cursor"`
	Revision int64         `json:"revision"`
}

type SignInCursor struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

type SignInStep struct {
	Verb    string
	Harness string
	Account string
	Machine string
	ID      string
	Text    Secret
	Paste   Secret
	Key     string
}

const (
	signInStart = ""
	signInInput = "/input"
	signInStop  = "/stop"
	signInPath  = "/accounts/sign-in"
	signInWait  = 45 * time.Second
	signInOpens = 5 * time.Minute
	signInKept  = time.Minute
	signInLost  = "the Board restarted, or another window closed the sign-in"
)

func (s SignInStep) body() map[string]string {
	if s.Verb == signInStart {
		out := map[string]string{"harness": s.Harness, "account": s.Account}
		if s.Machine != "" {
			out["machine"] = s.Machine
		}
		return out
	}
	out := map[string]string{"id": s.ID}
	for name, v := range map[string]string{"text": s.Text.Reveal(), "paste": s.Paste.Reveal(), "key": s.Key} {
		if v != "" {
			out[name] = v
		}
	}
	return out
}

func (c *HTTPClient) SignIn(ctx context.Context, fleet string, after int64) (*SignIn, error) {
	if c.Paired {
		return nil, errLoginsPaired
	}
	ctx = context.WithValue(ctx, longWait{}, true)
	token, err := c.prepare(ctx, fleet)
	if err != nil {
		return nil, err
	}
	var out struct {
		SignIn *SignIn `json:"sign_in"`
	}
	_, err = c.getWith(ctx, fleet, token, signInPath+"?after="+strconv.FormatInt(after, 10), &out)
	return out.SignIn, err
}

func (c *HTTPClient) SignInRun(ctx context.Context, fleet string, step SignInStep) (*SignIn, error) {
	if c.Paired {
		return nil, errLoginsPaired
	}
	var out struct {
		SignIn *SignIn `json:"sign_in"`
	}
	_, err := c.post(context.WithValue(ctx, longWait{}, true), fleet, signInPath+step.Verb, step.body(), &out)
	return out.SignIn, err
}

func (r *Router) SignIn(ctx context.Context, fleet string, after int64) (*SignIn, error) {
	return route(r, fleet, func(m ReadModel) (*SignIn, error) { return m.SignIn(ctx, fleet, after) })
}

func (r *Router) SignInRun(ctx context.Context, fleet string, step SignInStep) (*SignIn, error) {
	return route(r, fleet, func(m ReadModel) (*SignIn, error) { return m.SignInRun(ctx, fleet, step) })
}

func (s *SignIn) about() string {
	who, program := accountOn(s.Harness, s.Account, s.Machine), harnessName(s.Harness)
	switch {
	case s.SignedIn && s.Running:
		return who + " is signed in. Answer what " + program + " still asks, or press Finish."
	case s.SignedIn:
		return who + " is signed in."
	case !s.Running:
		return "The sign-in of " + who + " did not finish: " + shownText(s.Why) + "."
	}
	say := "This is " + program + "'s own screen"
	if s.Machine != "" {
		say += " on " + shownText(s.Machine)
	}
	say += ". Type in it as in a terminal. A link opens with a click, and a code "
	if s.Machine != "" && s.Harness == "codex" {
		return say + "that it shows goes into the browser: mark it here and copy it."
	}
	return say + "is pasted right here."
}

func (s *SignIn) ended() string {
	return "Your keys no longer go to " + harnessName(s.Harness) + ". Tab moves on to the buttons."
}

type signInState struct {
	can      bool
	now      *SignIn
	gen      int
	starting string
	reading  bool
	queue    []SignInStep
	sending  bool
	ending   bool
	err      string
	refused  string
	say      string

	focus  bool
	typing bool
	leave  bool
	toLink bool
	onLink bool
	reveal bool

	press, mark [2]int
	marked      bool
}

func (a *App) resetSignIn() { a.si = signInState{gen: a.si.gen + 1} }

func (a *App) showSignIn(now *SignIn) {
	a.si = signInState{can: a.si.can, gen: a.si.gen + 1, now: now, focus: true, reveal: true}
	a.forgetSignIn()
	if a.Post != nil {
		a.watchSignIn()
	}
}

func (a *App) forgetSignIn() {
	if a.si.now.Running {
		return
	}
	id := a.si.now.ID
	forget := func() {
		if now := a.si.now; now != nil && now.ID == id {
			now.Screen, now.Cursor = "", nil
			a.si.leave = a.si.leave || a.si.onLink
		}
	}
	a.clock().After(signInKept, func() {
		if a.Post != nil {
			a.Post(forget)
			return
		}
		forget()
	})
}

func (a *App) closeSignIn() {
	now := a.si.now
	a.si = signInState{can: a.si.can, gen: a.si.gen + 1}
	a.li.focus = Login{Harness: now.Harness, Name: now.Account, Machine: now.Machine}.key() + ":more"
	a.loadSigned(now.Machine)
}

func (a *App) loadSigned(machine string) {
	if machine == "" {
		a.loadLogins()
		return
	}
	far := a.machineLogins(machine)
	far.gen++
	far.busy, far.fresh = false, false
}

func (a *App) startSignIn(harness, account, machine string) {
	if a.Model == nil || a.Fleet.ID == "" || a.si.starting != "" || a.loginRun().key != "" {
		return
	}
	read, fleet, fleetName := a.Model, a.Fleet.ID, a.Fleet.Name
	key, who := Login{Harness: harness, Name: account, Machine: machine}.key(), accountOn(harness, account, machine)
	a.si.gen++
	gen := a.si.gen
	a.si.starting, a.si.err = key, ""
	delete(a.li.failed, key)
	a.offThreadFor(signInOpens, func(ctx context.Context) func() {
		got, err := read.SignInRun(ctx, fleet, SignInStep{Verb: signInStart, Harness: harness, Account: account, Machine: machine})
		return func() {
			if a.si.gen != gen {
				return
			}
			a.si.starting = ""
			if err == nil && got != nil {
				a.showSignIn(got)
				return
			}
			why := "the board did not open the sign-in"
			if err != nil {
				why = skillsFriendly(err)
			}
			switch {
			case a.Screen != AccountsScreen:
				a.accountsNotice("The sign-in of "+who, key, why, true, fleet, fleetName)
			case a.si.now != nil:
				a.si.err, a.si.say, a.si.leave = why, why, true
			default:
				a.li.failed = withEntry(a.li.failed, key, why)
				a.acc.say = why
				a.focusLogin(key + ":sign-in")
			}
		}
	})
}

func (a *App) watchSignIn() {
	now := a.si.now
	if a.Model == nil || now == nil || !now.Running || a.si.reading || a.si.ending {
		return
	}
	read, fleet, gen, after := a.Model, a.Fleet.ID, a.si.gen, now.Revision
	a.si.reading = true
	a.offThreadFor(signInWait, func(ctx context.Context) func() {
		got, err := read.SignIn(ctx, fleet, after)
		return func() {
			if a.si.gen != gen {
				return
			}
			a.si.reading = false
			if err != nil {
				a.si.err = "The screen could not be read: " + skillsFriendly(err)
				return
			}
			a.takeSignIn(got)
			if a.Post != nil {
				a.watchSignIn()
			}
		}
	})
}

func (a *App) takeSignIn(got *SignIn) {
	if a.si.ending {
		return
	}
	was := a.si.now
	a.si.err = ""
	if got == nil || got.ID != was.ID {
		if !was.Running {
			return
		}
		lost := *was
		lost.Running, lost.Why, lost.Cursor = false, signInLost, nil
		got = &lost
		a.si.gen++
		a.si.queue = nil
	}
	if got.Revision < was.Revision {
		return
	}
	a.si.now = got
	a.forgetSignIn()
	if got.Cursor != nil && (was.Cursor == nil || was.Cursor.Line != got.Cursor.Line) {
		a.si.reveal = true
	}
	if was.Running && !got.Running && (a.si.typing || a.si.onLink) {
		a.si.focus, a.si.toLink = true, false
	}
	if got.SignedIn != was.SignedIn || got.Running != was.Running {
		a.si.say = got.about()
		if !got.Running && !got.SignedIn {
			a.si.say += " " + got.ended()
		}
		a.loadSigned(got.Machine)
	}
}

func (a *App) typeSignIn(step SignInStep) {
	now := a.si.now
	if now == nil || !now.Running || a.si.ending || step.Text == "" && step.Paste == "" && step.Key == "" {
		return
	}
	a.si.marked, a.si.reveal, a.si.refused = false, true, ""
	if last := len(a.si.queue) - 1; last >= 0 && step.Text != "" && a.si.queue[last].Text != "" {
		a.si.queue[last].Text += step.Text
	} else {
		step.Verb, step.ID = signInInput, now.ID
		a.si.queue = append(a.si.queue, step)
	}
	a.sendSignIn()
}

func (a *App) sendSignIn() {
	if a.Model == nil || a.si.sending || len(a.si.queue) == 0 {
		return
	}
	read, fleet, gen, step := a.Model, a.Fleet.ID, a.si.gen, a.si.queue[0]
	a.si.queue = append([]SignInStep(nil), a.si.queue[1:]...)
	a.si.sending = true
	a.offThreadFor(signInWait, func(ctx context.Context) func() {
		got, err := read.SignInRun(ctx, fleet, step)
		return func() {
			if a.si.gen != gen {
				return
			}
			a.si.sending = false
			if err != nil {
				a.si.queue = nil
				a.si.refused = "Your last keys may not have reached " + harnessName(a.si.now.Harness) + ": " + skillsFriendly(err)
				a.si.say = a.si.refused
				return
			}
			a.takeSignIn(got)
			a.sendSignIn()
		}
	})
}

func (a *App) stopSignIn() {
	now := a.si.now
	if a.Model == nil || a.si.ending {
		return
	}
	read, fleet, gen := a.Model, a.Fleet.ID, a.si.gen
	a.si.ending, a.si.queue = true, nil
	a.offThreadFor(loginsWait, func(ctx context.Context) func() {
		_, err := read.SignInRun(ctx, fleet, SignInStep{Verb: signInStop, ID: now.ID})
		return func() {
			if a.si.gen != gen {
				return
			}
			a.si.ending = false
			var api *APIError
			if err == nil || errors.As(err, &api) && api.Status == http.StatusNotFound || !a.si.now.Running {
				a.closeSignIn()
				return
			}
			a.si.refused = "The sign-in could not be closed: " + skillsFriendly(err)
			a.si.say = a.si.refused
		}
	})
}
