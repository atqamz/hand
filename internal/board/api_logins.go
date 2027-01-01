package board

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"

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
	Harness string        `json:"harness"`
	Name    string        `json:"name"`
	Folder  string        `json:"folder,omitempty"`
	State   string        `json:"state"`
	Why     string        `json:"why,omitempty"`
	Uses    []APILoginUse `json:"uses"`
}

type APILoginUse struct {
	Fleet   string `json:"fleet"`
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

const loginNotChecked = "not checked"

type fleetAccounts struct {
	name     string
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
	out := []fleetAccounts{readFleetAccounts(ctx, b.st, own.Name)}
	for _, e := range entries {
		if e.ID == own.ID || e.State == "missing" || e.State == "moved" {
			continue
		}
		f := fleetAccounts{name: cmp.Or(e.Name, e.ID)}
		if e.State != "ok" {
			f.err = errors.New(e.State)
		} else if st, err := state.OpenRead(filepath.Join(e.Home, "hand.db")); err != nil {
			f.err = err
		} else {
			f = readFleetAccounts(ctx, st, f.name)
			_ = st.Close()
		}
		out = append(out, f)
	}
	return out, nil
}

func readFleetAccounts(ctx context.Context, st *state.Store, name string) fleetAccounts {
	f := fleetAccounts{name: name}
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
		out = append(out, APILoginUse{Fleet: f.name})
	}
	for _, d := range f.defaults {
		if d.Project != "" && d.Harness == harnessName && d.Name == account {
			out = append(out, APILoginUse{Fleet: f.name, Project: d.Project})
		}
	}
	if harnessName == budget.Harness && f.spare == account {
		out = append(out, APILoginUse{Fleet: f.name, Spare: true})
	}
	return out
}

func (b *Board) apiLoginsData(ctx context.Context) (APILogins, error) {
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
	for _, f := range fleets {
		if f.err != nil {
			out.Problem = "fleet " + f.name + " cannot be read, so what it uses is not shown"
		}
	}
	listed, err := harness.LoadAccounts(b.o.Harness.Getenv)
	if err != nil {
		out.Problem = accountFault(err)
	}
	var states []LoginState
	if b.o.Logins != nil {
		states = b.o.Logins(ctx, listed)
	}
	for _, h := range []string{"claude", "codex"} {
		rows := []APILogin{{Harness: h, Name: state.DefaultAccount, State: loginNotChecked}}
		for i, a := range listed {
			if a.Harness == h {
				row := APILogin{Harness: h, Name: a.Name, Folder: a.Folder, State: loginNotChecked}
				if i < len(states) {
					row.State, row.Why = states[i].State, Scrub(states[i].Why)
				}
				rows = append(rows, row)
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
	data, err := b.apiLoginsData(r.Context())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, since, data)
}

func (b *Board) apiLoginsChanged(w http.ResponseWriter, ctx context.Context, reply apiReply, err error) {
	b.apiAccountsReply(w, ctx, reply, err, func() (any, error) { return b.apiLoginsData(ctx) })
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
	if project == "" && harnessName == budget.Harness {
		spare, err := b.st.AccountSpare(ctx, harnessName)
		if err != nil {
			return err
		}
		if spare != "" && spare == cmp.Or(name, state.DefaultAccount) {
			return fmt.Errorf("%w: %s (%s) is the spare account of this fleet; turn the spare off first", state.ErrConflict, harnessName, spare)
		}
	}
	_, err := b.st.SetAccountDefault(ctx, project, harnessName, name)
	return err
}
