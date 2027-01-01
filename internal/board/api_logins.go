package board

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/budget"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

type LoginState struct{ State, Why string }

type APILogins struct {
	Accounts []APILogin       `json:"accounts"`
	Projects []string         `json:"projects"`
	Defaults []APILoginChoice `json:"defaults"`
	Problem  string           `json:"problem,omitempty"`
}

type APILogin struct {
	Harness  string        `json:"harness"`
	Name     string        `json:"name"`
	Folder   string        `json:"folder,omitempty"`
	State    string        `json:"state"`
	Why      string        `json:"why,omitempty"`
	Unlisted bool          `json:"unlisted,omitempty"`
	Uses     []APILoginUse `json:"uses"`
}

type APILoginUse struct {
	Fleet   string `json:"fleet"`
	FleetID string `json:"fleet_id"`
	Project string `json:"project,omitempty"`
	Spare   bool   `json:"spare,omitempty"`
}

type APILoginChoice struct {
	Harness string `json:"harness"`
	Project string `json:"project,omitempty"`
	Account string `json:"account"`
}

type apiLoginDefaultBody struct {
	Harness string  `json:"harness"`
	Account *string `json:"account"`
	Project string  `json:"project"`
}

const (
	loginNotChecked = "not checked"
	loginsAge       = 15 * time.Second
)

type loginChecks struct {
	mu     sync.Mutex
	listed []harness.Account
	states shared[map[harness.Account]LoginState]
}

func (b *Board) loginStates(ctx context.Context, listed []harness.Account) (map[harness.Account]LoginState, error) {
	if b.o.Logins == nil || len(listed) == 0 {
		return nil, nil
	}
	c := &b.logins
	c.mu.Lock()
	if !slices.Equal(c.listed, listed) {
		c.listed = listed
		c.states.drop()
	}
	c.mu.Unlock()
	return c.states.get(ctx, loginsAge, func(ctx context.Context) (map[harness.Account]LoginState, error) {
		out := map[harness.Account]LoginState{}
		for i, s := range b.o.Logins(ctx, listed) {
			out[listed[i]] = s
		}
		return out, nil
	})
}

type fleetAccounts struct {
	id, name string
	defaults state.AccountDefaults
	spare    string
	err      error
}

func (b *Board) accountFleets(ctx context.Context) ([]fleetAccounts, error) {
	own, err := b.st.Fleet(ctx)
	if err != nil {
		return nil, err
	}
	root, err := fleet.LookupRoot(b.o.Harness.Getenv)
	if err != nil {
		return nil, err
	}
	entries, err := fleet.List(root)
	if err != nil {
		return nil, err
	}
	out := []fleetAccounts{readFleetAccounts(ctx, b.st, own.ID, own.Name)}
	for _, e := range entries {
		if e.ID == own.ID || e.State == "missing" || e.State == "moved" {
			continue
		}
		f := fleetAccounts{id: e.ID, name: cmp.Or(e.Name, e.ID)}
		if e.State != "ok" {
			f.err = errors.New(e.State)
		} else if st, err := state.OpenRead(filepath.Join(e.Home, "hand.db")); err != nil {
			f.err = err
		} else {
			f = readFleetAccounts(ctx, st, f.id, f.name)
			_ = st.Close()
		}
		out = append(out, f)
	}
	return out, nil
}

func readFleetAccounts(ctx context.Context, st *state.Store, id, name string) fleetAccounts {
	f := fleetAccounts{id: id, name: name}
	if f.defaults, f.err = st.AccountDefaults(ctx); f.err != nil {
		return f
	}
	f.spare, f.err = st.AccountSpare(ctx, budget.Harness)
	return f
}

func (f fleetAccounts) uses(harnessName, account string) []APILoginUse {
	var out []APILoginUse
	if f.err != nil {
		return out
	}
	if cmp.Or(f.defaults.Named("", harnessName), state.DefaultAccount) == account {
		out = append(out, APILoginUse{Fleet: f.name, FleetID: f.id})
	}
	for _, d := range f.defaults {
		if d.Project != "" && d.Harness == harnessName && d.Name == account {
			out = append(out, APILoginUse{Fleet: f.name, FleetID: f.id, Project: d.Project})
		}
	}
	if harnessName == budget.Harness && f.spare == account {
		out = append(out, APILoginUse{Fleet: f.name, FleetID: f.id, Spare: true})
	}
	return out
}

func (f fleetAccounts) chosen(harnessName string) []string {
	var out []string
	for _, d := range f.defaults {
		if d.Harness == harnessName {
			out = append(out, d.Name)
		}
	}
	if harnessName == budget.Harness && f.spare != "" {
		out = append(out, f.spare)
	}
	return out
}

func (b *Board) apiLoginsData(ctx context.Context, check bool) (APILogins, error) {
	out := APILogins{Projects: []string{}, Defaults: []APILoginChoice{}}
	projects, err := b.st.Projects(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range projects {
		out.Projects = append(out.Projects, p.Name)
	}
	defaults, err := b.st.AccountDefaults(ctx)
	if err != nil {
		return out, err
	}
	for _, d := range defaults {
		out.Defaults = append(out.Defaults, APILoginChoice{Harness: d.Harness, Project: d.Project, Account: d.Name})
	}
	fleets, err := b.accountFleets(ctx)
	if err != nil {
		return out, err
	}
	var problems []string
	for _, f := range fleets {
		if f.err != nil {
			problems = append(problems, "fleet "+f.name+" cannot be read, so what it uses is not shown")
		}
	}
	listed, listFault := harness.LoadAccounts(b.o.Harness.Getenv)
	if listFault != nil {
		problems = append(problems, accountFault(listFault))
	}
	out.Problem = strings.Join(problems, "; ")
	states := b.logins.states.last()
	if check {
		if states, err = b.loginStates(ctx, listed); err != nil {
			return out, err
		}
	}
	for _, h := range []string{"claude", "codex"} {
		rows := []APILogin{{Harness: h, Name: state.DefaultAccount, State: loginNotChecked}}
		for _, a := range listed {
			if a.Harness == h {
				row := APILogin{Harness: h, Name: a.Name, Folder: a.Folder, State: loginNotChecked}
				if s, ok := states[a]; ok {
					row.State, row.Why = s.State, Scrub(s.Why)
				}
				rows = append(rows, row)
			}
		}
		for _, f := range fleets {
			for _, name := range f.chosen(h) {
				if !slices.ContainsFunc(rows, func(l APILogin) bool { return l.Name == name }) {
					rows = append(rows, APILogin{Harness: h, Name: name, State: loginNotChecked, Unlisted: listFault == nil})
				}
			}
		}
		slices.SortFunc(rows[1:], func(a, b APILogin) int { return cmp.Compare(a.Name, b.Name) })
		for i := range rows {
			rows[i].Uses = []APILoginUse{}
			for _, f := range fleets {
				rows[i].Uses = append(rows[i].Uses, f.uses(h, rows[i].Name)...)
			}
		}
		out.Accounts = append(out.Accounts, rows...)
	}
	return out, nil
}

const loginsWhat = "see or change the accounts of this computer"

func (b *Board) apiLogins(w http.ResponseWriter, r *http.Request) {
	if !b.apiHostOnly(w, r, loginsWhat) {
		return
	}
	if b.o.Harness.Getenv == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the board's controls are off")
		return
	}
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	data, err := b.apiLoginsData(r.Context(), true)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, since, data)
}

func (b *Board) apiLoginsChanged(w http.ResponseWriter, ctx context.Context, reply apiReply, err error) {
	b.apiAccountsReply(w, ctx, reply, err, func() (any, error) { return b.apiLoginsData(ctx, false) })
}

func (b *Board) apiLoginDefault(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"harness": "claude", "account": "work"}, with "project" for one project and "" as the account to clear the choice`
	var in apiLoginDefaultBody
	if !b.apiAccountsControl(w, r, loginsWhat) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if in.Account == nil || harness.AccountVar(in.Harness) == "" {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	ctx, name := r.Context(), *in.Account
	who := "this fleet"
	if in.Project != "" {
		who = "project " + in.Project
	}
	receipt := "New work of " + who + " uses " + in.Harness + " (" + name + ")"
	if name == "" {
		receipt = "No " + in.Harness + " account is chosen for " + who + " now"
	}
	b.apiLoginsChanged(w, ctx, apiReply{receipt: receipt}, b.chooseLogin(ctx, in.Project, in.Harness, name))
}

func (b *Board) chooseLogin(ctx context.Context, project, harnessName, name string) error {
	if name != "" && name != state.DefaultAccount {
		listed, err := harness.LoadAccounts(b.o.Harness.Getenv)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(listed, func(a harness.Account) bool { return a.Harness == harnessName && a.Name == name }) {
			return fmt.Errorf("%w: accounts.json has no %s account %q", state.ErrNotFound, harnessName, name)
		}
	}
	_, err := b.st.SetAccountDefault(ctx, project, harnessName, name)
	if errors.Is(err, state.ErrInvalid) {
		spare, spareErr := b.st.AccountSpare(ctx, harnessName)
		if spareErr == nil && spare != "" && spare == cmp.Or(name, state.DefaultAccount) {
			return fmt.Errorf("%w: %s (%s) is the spare account of this fleet; turn the spare off first", state.ErrConflict, harnessName, spare)
		}
	}
	return err
}
