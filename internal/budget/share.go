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
	Used, Open float64
	Reset      time.Time
	Until      time.Time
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
		if ok {
			s.Known, s.Used, s.Reset = true, r.Used, r.Reset
			s.Open, s.Until = Open(e.Daily, now, r.Reset)
		}
		shares = append(shares, s)
	}
	return shares, nil
}

func (s Share) Label() string { return s.Harness + " (" + s.Account + ")" }

func (s Share) Status() string {
	if !s.Known {
		return "no reading yet"
	}
	return percent(s.Used) + "% of the week used, " + s.open()
}

func (s Share) String() string { return s.Label() + " " + s.Status() }

func (s Share) open() string {
	return percent(s.Open) + "% open until " + s.Until.Format("Mon 15:04")
}

func (s Share) Near() bool { return s.Known && s.Open >= warnBelow && s.Used >= s.Open-warnBelow }

func (s Share) Warning() string {
	return s.Label() + " is near your share: " + percent(s.Used) + "% used, " + s.open() + "."
}
