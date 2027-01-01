package board

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
)

const (
	machineText = 500
	machineUses = 50
	machineRoom = state.MaxOrderAnswer / 2
)

var machineWait = 100 * time.Second

var errNoAnswer = errors.New("no answer from the machine")

type APIMachineLogins struct {
	Machine  string     `json:"machine"`
	Accounts []APILogin `json:"accounts"`
	Problem  string     `json:"problem,omitempty"`
}

type machineAnswer struct {
	Accounts []APILogin `json:"accounts"`
	Problem  string     `json:"problem,omitempty"`
	Receipt  string     `json:"receipt,omitempty"`
	Warn     string     `json:"warn,omitempty"`
}

type MachineLogins struct {
	Getenv  func(string) string
	Logins  func(context.Context, []harness.Account) []LoginState
	SignOut func(context.Context, harness.Account) error
}

func (m MachineLogins) Order(ctx context.Context, kind string, body []byte) (string, error) {
	var in apiLoginBody
	if err := json.Unmarshal(body, &in); err != nil {
		return "", errors.New("the order for the accounts cannot be read")
	}
	fleets := func(ctx context.Context) ([]fleetAccounts, []string, error) { return otherFleets(ctx, m.Getenv, "") }
	var reply apiReply
	var err error
	switch kind {
	case "accounts.add":
		reply, err = addLogin(m.Getenv, in)
	case "accounts.remove":
		reply, err = removeLogin(context.WithoutCancel(ctx), m.Getenv, m.SignOut, in, fleets)
	}
	if err != nil {
		return "", errors.New(accountFault(err))
	}
	out := machineAnswer{Receipt: reply.receipt, Warn: reply.warn}
	if all, _, err := fleets(ctx); err != nil {
		out.Problem = "the accounts could not be read: " + accountFault(err)
	} else {
		listed, fault := harness.LoadAccounts(m.Getenv)
		states := map[harness.Account]LoginState{}
		for i, s := range m.Logins(ctx, listed) {
			states[listed[i]] = s
		}
		out.Accounts, out.Problem = listLogins(all, listed, fault, states)
	}
	raw, err := json.Marshal(out)
	if err == nil && len(raw) > machineRoom {
		out.Accounts, out.Problem = nil, "the list of its accounts is too long to send"
		raw, err = json.Marshal(out)
	}
	return string(raw), err
}

func (b *Board) apiMachineCheck(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"machine": "attic"}`
	var in struct {
		Machine string `json:"machine"`
	}
	if !b.apiAccountsControl(w, r, loginsWhat) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if in.Machine == "" {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	b.apiMachine(w, r, in.Machine, "accounts.list", apiLoginBody{})
}

func (b *Board) apiMachine(w http.ResponseWriter, r *http.Request, name, kind string, in apiLoginBody) {
	got, err := b.machineOrder(r.Context(), name, kind, in)
	if errors.Is(err, errNoAnswer) {
		b.apiFail(w, http.StatusGatewayTimeout, "no_answer", strings.TrimPrefix(err.Error(), errNoAnswer.Error()+": "))
		return
	}
	reply := apiReply{receipt: got.Receipt, warn: got.Warn}
	b.apiAccountsReply(w, r.Context(), reply, err, func() (any, error) {
		return APIMachineLogins{Machine: name, Accounts: got.Accounts, Problem: got.Problem}, nil
	})
}

func (b *Board) machineReady(ctx context.Context, name string) (state.Runner, error) {
	rn, err := b.st.RunnerNamed(ctx, name)
	switch {
	case err != nil:
		return rn, err
	case rn.OtherBuild(b.build()):
		return rn, fmt.Errorf("%w: %s runs another version of Hand; %s", state.ErrConflict, rn.Name, state.RunnerUpdate)
	case rn.State != state.RunnerConnected:
		return rn, fmt.Errorf("%w: %s is not connected; run `hand runner run` on it", state.ErrConflict, rn.Name)
	}
	return rn, nil
}

func (b *Board) machineOrder(ctx context.Context, name, kind string, in apiLoginBody) (machineAnswer, error) {
	var out machineAnswer
	rn, err := b.machineReady(ctx, name)
	if err != nil {
		return out, err
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		return out, err
	}
	own := readFleetAccounts(ctx, b.st, f.ID, f.Name, rn.ID)
	if kind == "accounts.remove" {
		if err := loginInUse([]fleetAccounts{own}, harness.Account{Harness: in.Harness, Name: in.Account}); err != nil {
			return out, err
		}
	}
	body, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	given := b.clock()
	o, err := b.st.EnqueueOrder(ctx, rn.ID, kind, string(body))
	if err != nil {
		return out, err
	}
	b.ordered.Store(o.ID, given)
	answer, err := b.awaitMachine(ctx, rn, o)
	if err != nil {
		return out, err
	}
	if answer.Error != "" {
		return out, fmt.Errorf("%w: %s: %s", state.ErrConflict, rn.Name, plainLine(answer.Error))
	}
	if err := json.Unmarshal([]byte(answer.Output), &out); err != nil {
		return out, fmt.Errorf("%w: %s sent an answer that cannot be read; check its accounts again", errNoAnswer, rn.Name)
	}
	return out.from(own), nil
}

func (b *Board) awaitMachine(ctx context.Context, rn state.Runner, o state.Order) (runner.Answer, error) {
	unknown := func(why string) error {
		if o.Kind != "accounts.list" {
			why += ", so the change may or may not have been made"
		}
		return fmt.Errorf("%w: %s %s; check its accounts again", errNoAnswer, rn.Name, why)
	}
	ctx, cancel := b.untilStop(ctx)
	defer cancel()
	late := time.NewTimer(machineWait)
	defer late.Stop()
	tick := time.NewTicker(b.o.Tick)
	defer tick.Stop()
	for {
		got, err := b.st.Order(ctx, rn.ID, o.ID)
		if errors.Is(err, state.ErrNotFound) {
			return runner.Answer{}, unknown("is no longer paired")
		}
		if err != nil && ctx.Err() == nil {
			return runner.Answer{}, unknown("gave an answer that could not be read")
		}
		if got.Answered() {
			var ans runner.Answer
			if err := json.Unmarshal([]byte(got.Answer), &ans); err != nil {
				return ans, unknown("sent an answer that cannot be read")
			}
			if ans.Unknown {
				return ans, unknown("stopped before it finished")
			}
			return ans, nil
		}
		if now, err := b.st.Runner(ctx, rn.ID); err == nil && now.State != state.RunnerConnected {
			return runner.Answer{}, unknown("went away before it answered")
		}
		select {
		case <-ctx.Done():
			return runner.Answer{}, unknown("did not answer")
		case <-late.C:
			return runner.Answer{}, unknown("did not answer in " + machineWait.String())
		case <-tick.C:
		}
	}
}

func (a machineAnswer) from(own fleetAccounts) machineAnswer {
	known := []string{loginSignedIn, loginSignedOut, "no folder", "unknown"}
	rows := []APILogin{}
	for _, l := range a.Accounts {
		seen := slices.ContainsFunc(rows, func(r APILogin) bool { return r.Harness == l.Harness && r.Name == l.Name })
		if seen || harness.AccountVar(l.Harness) == "" || l.Name != state.DefaultAccount && !state.ValidProjectName(l.Name) {
			continue
		}
		row := APILogin{Harness: l.Harness, Name: l.Name, Folder: plainLine(l.Folder), State: l.State, Why: plainLine(l.Why), Unlisted: l.Unlisted, Uses: append([]APILoginUse{}, own.uses(l.Harness, l.Name)...)}
		if l.Name == state.DefaultAccount {
			row.Folder, row.State, row.Why = "", loginNotChecked, ""
		} else if !slices.Contains(known, l.State) {
			row.State = "unknown"
		}
		for _, u := range l.Uses[:min(len(l.Uses), machineUses)] {
			if state.FleetID.MatchString(u.FleetID) && u.FleetID != own.id {
				row.Uses = append(row.Uses, APILoginUse{Fleet: cmp.Or(plainLine(u.Fleet), u.FleetID), FleetID: u.FleetID, Project: plainLine(u.Project), Spare: u.Spare})
			}
		}
		rows = append(rows, row)
	}
	for _, h := range []string{"claude", "codex"} {
		for _, name := range own.chosen(h) {
			if !slices.ContainsFunc(rows, func(r APILogin) bool { return r.Harness == h && r.Name == name }) {
				rows = append(rows, APILogin{Harness: h, Name: name, State: loginNotChecked, Unlisted: a.Problem == "", Uses: append([]APILoginUse{}, own.uses(h, name)...)})
			}
		}
	}
	name := func(l APILogin) string {
		if l.Name == state.DefaultAccount {
			return ""
		}
		return l.Name
	}
	slices.SortFunc(rows, func(a, b APILogin) int {
		return cmp.Or(cmp.Compare(a.Harness, b.Harness), cmp.Compare(name(a), name(b)))
	})
	if own.err != nil {
		a.Problem = strings.TrimPrefix(a.Problem+"; what this fleet uses could not be read", "; ")
	}
	return machineAnswer{Accounts: rows, Problem: plainLine(a.Problem), Receipt: plainLine(a.Receipt), Warn: plainLine(a.Warn)}
}

func plainLine(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		switch {
		case unicode.IsSpace(c) || unicode.IsControl(c):
			return ' '
		case !unicode.IsPrint(c):
			return -1
		}
		return c
	}, s)), " ")
	if rs := []rune(s); len(rs) > machineText {
		return string(rs[:machineText]) + "…"
	}
	return s
}
