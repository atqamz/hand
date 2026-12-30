package budget

import (
	"slices"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

const warnBelow = 5

type Share struct {
	Entry
	Known      bool
	Unlisted   bool
	Held       bool
	Used, Open float64
	Reset      time.Time
	Until      time.Time
	Opens      time.Time
	Then       float64
	now        time.Time
}

func Shares(getenv func(string) string, now time.Time) ([]Share, error) {
	entries, err := Load(getenv)
	if err != nil || len(entries) == 0 {
		return nil, err
	}
	root, err := fleet.LookupRoot(getenv)
	if err != nil {
		return nil, err
	}
	accounts, fault := harness.LoadAccounts(getenv)
	shares := make([]Share, 0, len(entries))
	for _, e := range entries {
		s := Share{Entry: e}
		s.Unlisted = fault == nil && e.Account != state.DefaultAccount &&
			!slices.ContainsFunc(accounts, func(a harness.Account) bool { return a.Harness == e.Harness && a.Name == e.Account })
		r, ok, err := Read(root, e.Account, now)
		if err != nil {
			return nil, err
		}
		if !ok && !r.Reset.IsZero() {
			r = Reading{Reset: r.Reset.Add(week)}
			open, _ := Open(e.Daily, now, r.Reset)
			ok = open == 0
		}
		if ok {
			s.Known, s.Used, s.Reset, s.now = true, r.Used, r.Reset, now
			s.Open, s.Until = Open(e.Daily, now, r.Reset)
			if reached(s.Used, s.Open) {
				s.Held = !s.Unlisted
				s.Opens, s.Then = nextOpen(e.Daily, s.Used, now, r.Reset)
			}
		}
		shares = append(shares, s)
	}
	return shares, nil
}

func Held(getenv func(string) string, harnessName, account string, now time.Time) (Share, bool, error) {
	if harnessName != Harness {
		return Share{}, false, nil
	}
	shares, err := Shares(getenv, now)
	i := slices.IndexFunc(shares, func(s Share) bool { return s.Account == named(account) })
	if err != nil || i < 0 {
		return Share{}, false, err
	}
	return shares[i], shares[i].Held, nil
}

func (s Share) Label() string { return s.Harness + " (" + s.Account + ")" }

func (s Share) Status() string {
	switch {
	case !s.Known:
		return "no reading yet, not held"
	case s.Held:
		return percent(s.Used) + "% used, " + s.held() + " (" + percent(s.Then) + "% opens)"
	}
	return percent(s.Used) + "% of the week used, " + s.open()
}

func (s Share) String() string { return s.Label() + " " + s.Status() }

func (s Share) At(t time.Time) string {
	t = t.In(s.now.Location())
	if t.Sub(s.now) >= 6*24*time.Hour {
		return t.Format("Mon 2 Jan 15:04")
	}
	return t.Format("Mon 15:04")
}

func (s Share) open() string { return percent(s.Open) + "% open until " + s.At(s.Until) }

func (s Share) held() string { return percent(s.Open) + "% open: held until " + s.At(s.Opens) }

func (s Share) Near() bool { return s.Known && s.Open >= warnBelow && s.Used >= s.Open-warnBelow }

func (s Share) Warning() string {
	if s.Held {
		return s.Label() + " is at your own share: " + s.Status() + "."
	}
	return s.Label() + " is near your share: " + percent(s.Used) + "% used, " + s.open() + "."
}

func (s Share) Refusal() string {
	return s.Label() + " is at your own share: " + percent(s.Used) + "% of the week used, " + s.held()
}
