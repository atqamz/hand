package board

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/budget"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/runner"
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
	Lacks    []string      `json:"lacks,omitempty"`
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

type apiLoginBody struct {
	Harness string `json:"harness"`
	Account string `json:"account"`
	SignOut bool   `json:"sign_out"`
}

type apiMachineLoginBody struct {
	apiLoginBody
	Machine string `json:"machine"`
}

type apiLoginDefaultBody struct {
	Harness string  `json:"harness"`
	Account *string `json:"account"`
	Project string  `json:"project"`
}

const (
	loginNotChecked = "not checked"
	loginSignedIn   = "ok"
	loginSignedOut  = "not signed in"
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
	wait := c.states.join(loginsAge, func(ctx context.Context) (map[harness.Account]LoginState, error) {
		out := map[harness.Account]LoginState{}
		for i, s := range b.o.Logins(ctx, listed) {
			out[listed[i]] = s
		}
		return out, nil
	})
	c.mu.Unlock()
	return wait(ctx)
}

type fleetAccounts struct {
	id, name string
	defaults state.AccountDefaults
	spare    string
	busy     []busyAccount
	err      error
	own      bool
	joined   bool
}

type busyAccount struct{ ref, harness, account string }

func (b *Board) accountFleets(ctx context.Context) (out []fleetAccounts, away []string, err error) {
	own, err := b.st.Fleet(ctx)
	if err != nil {
		return nil, nil, err
	}
	others, away, err := otherFleets(ctx, b.o.Harness.Getenv, own.ID)
	if err != nil {
		return nil, nil, err
	}
	mine := readFleetAccounts(ctx, b.st, own.ID, own.Name, 0)
	mine.own = true
	return append([]fleetAccounts{mine}, others...), away, nil
}

func otherFleets(ctx context.Context, getenv func(string) string, own string) (out []fleetAccounts, away []string, err error) {
	root, err := fleet.LookupRoot(getenv)
	if err != nil {
		return nil, nil, err
	}
	entries, err := fleet.List(root)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.ID == own {
			continue
		}
		if e.State == "missing" || e.State == "moved" {
			away = append(away, cmp.Or(e.Name, e.ID))
			continue
		}
		f := fleetAccounts{id: e.ID, name: cmp.Or(e.Name, e.ID)}
		if e.State != "ok" {
			f.err = errors.New(e.State)
		} else {
			f = openFleetAccounts(ctx, e.Home, f.id, f.name)
		}
		out = append(out, f)
	}
	joined, err := os.ReadDir(filepath.Join(root, "runner"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	for _, e := range joined {
		home := filepath.Join(runner.Dir(root, e.Name()), "home")
		if _, err := os.Stat(filepath.Join(home, "hand.db")); !state.FleetID.MatchString(e.Name()) || errors.Is(err, fs.ErrNotExist) {
			continue
		}
		f := openFleetAccounts(ctx, home, e.Name(), "")
		f.joined = true
		out = append(out, f)
	}
	return out, away, nil
}

func openFleetAccounts(ctx context.Context, home, id, name string) fleetAccounts {
	st, err := state.OpenRead(filepath.Join(home, "hand.db"))
	if err != nil {
		return fleetAccounts{id: id, name: cmp.Or(name, id), err: err}
	}
	defer st.Close()
	if name == "" {
		f, err := st.Fleet(ctx)
		if err != nil {
			return fleetAccounts{id: id, name: id, err: err}
		}
		name = cmp.Or(f.Name, id)
	}
	return readFleetAccounts(ctx, st, id, name, 0)
}

func readFleetAccounts(ctx context.Context, st *state.Store, id, name string, runnerID int64) fleetAccounts {
	f := fleetAccounts{id: id, name: name}
	if f.defaults, f.err = st.AccountDefaults(ctx); f.err != nil {
		return f
	}
	if f.spare, f.err = st.AccountSpare(ctx, budget.Harness); f.err != nil {
		return f
	}
	attempts, err := st.LiveAttempts(ctx)
	if err != nil {
		f.err = err
		return f
	}
	for _, a := range attempts {
		if a.RunnerID == runnerID {
			f.busy = append(f.busy, busyAccount{"worker " + state.AttemptRef(a.ID), a.Harness, a.Account})
		}
	}
	if runnerID != 0 {
		f.spare = ""
		return f
	}
	sup, live, err := st.LiveSupervisor(ctx)
	if live {
		f.busy = append(f.busy, busyAccount{"supervisor " + state.SupervisorRef(sup.ID), sup.Harness, sup.Account})
	}
	f.err = err
	return f
}

func (f fleetAccounts) uses(harnessName, account string) []APILoginUse {
	var out []APILoginUse
	if f.err != nil || f.joined {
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
	fleets, _, err := b.accountFleets(ctx)
	if err != nil {
		return out, err
	}
	listed, listFault := harness.LoadAccounts(b.o.Harness.Getenv)
	states := b.logins.states.last()
	if check {
		if states, err = b.loginStates(ctx, listed); err != nil {
			return out, err
		}
	}
	out.Accounts, out.Problem = listLogins(fleets, listed, listFault, states)
	for i, row := range out.Accounts {
		if row.Folder != "" {
			out.Accounts[i].Lacks = harness.Lacks(b.o.Harness.Getenv, harness.Account{Harness: row.Harness, Name: row.Name, Folder: row.Folder})
		}
	}
	return out, nil
}

func listLogins(fleets []fleetAccounts, listed []harness.Account, listFault error, states map[harness.Account]LoginState) (out []APILogin, problem string) {
	var problems []string
	for _, f := range fleets {
		if f.err != nil {
			problems = append(problems, "fleet "+f.name+" cannot be read, so what it uses is not shown")
		}
	}
	if listFault != nil {
		problems = append(problems, accountFault(listFault))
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
		out = append(out, rows...)
	}
	return out, strings.Join(problems, "; ")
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

func (b *Board) apiLoginAdd(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"harness": "claude", "account": "work"}`
	var in apiMachineLoginBody
	if !b.apiAccountsControl(w, r, loginsWhat) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if in.Account == "" || in.SignOut {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	if in.Machine != "" {
		b.apiMachine(w, r, in.Machine, "accounts.add", in.apiLoginBody)
		return
	}
	reply, err := addLogin(b.o.Harness.Getenv, in.apiLoginBody)
	b.apiLoginsChanged(w, r.Context(), reply, err)
}

func addLogin(getenv func(string) string, in apiLoginBody) (apiReply, error) {
	_, err := harness.AddAccount(getenv, in.Harness, in.Account)
	return apiReply{receipt: state.AccountLabel(in.Harness, in.Account) + " is added"}, err
}

func (b *Board) apiLoginRemove(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"harness": "claude", "account": "work"}, with "sign_out": true to sign it out too`
	var in apiMachineLoginBody
	if !b.apiAccountsControl(w, r, loginsWhat) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if in.Account == "" {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	if in.Machine != "" {
		b.apiMachine(w, r, in.Machine, "accounts.remove", in.apiLoginBody)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	signOut := b.o.SignOut
	if signOut != nil {
		signOut = func(ctx context.Context, a harness.Account) error {
			defer b.logins.states.forget()
			return b.o.SignOut(ctx, a)
		}
	}
	reply, err := removeLogin(ctx, b.o.Harness.Getenv, signOut, in.apiLoginBody, b.accountFleets)
	if err == nil && in.Harness == budget.Harness {
		if serr := b.st.DropAccountSpare(ctx, in.Harness, in.Account); serr != nil {
			reply = reply.and("the spare account could not be turned off: " + accountFault(serr))
		}
	}
	b.apiLoginsChanged(w, ctx, reply, err)
}

func removeLogin(ctx context.Context, getenv func(string) string, signOut func(context.Context, harness.Account) error, in apiLoginBody, read func(context.Context) ([]fleetAccounts, []string, error)) (apiReply, error) {
	label := state.AccountLabel(in.Harness, in.Account)
	reply := apiReply{receipt: label + " is removed; its folder stays"}
	var away []string
	unused := func(a harness.Account) error {
		if held, err := harness.SignInHeld(getenv, a); err != nil {
			return err
		} else if held {
			return fmt.Errorf("%w: %s is being signed in by this fleet or another one; cancel that sign-in first, or try again when it has started", state.ErrConflict, label)
		}
		fleets, gone, err := read(ctx)
		if err != nil {
			return err
		}
		away = gone
		return loginInUse(fleets, a)
	}
	err := harness.RemoveAccount(getenv, in.Harness, in.Account, unused, func(a harness.Account) error {
		if err := unused(a); err != nil || !in.SignOut {
			return err
		}
		if info, err := os.Stat(a.Folder); errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
			reply.receipt = label + " is removed; it had no folder to sign out"
			return nil
		}
		if signOut == nil {
			return fmt.Errorf("%w: this board cannot sign an account out", state.ErrConflict)
		}
		if err := signOut(ctx, a); err != nil {
			return fmt.Errorf("%w: %s could not be signed out, so it is not removed: %v", state.ErrConflict, label, err)
		}
		reply.receipt = label + " is signed out and removed; its folder stays"
		return nil
	})
	if len(away) > 0 {
		reply = reply.and("not checked, because the folder is missing or moved: fleet " + strings.Join(away, ", "))
	}
	if err == nil && in.Harness == budget.Harness {
		shares, serr := budget.Load(getenv)
		if _, has := budget.Find(shares, in.Harness, in.Account); has {
			serr = budget.Remove(getenv, in.Harness, in.Account)
		}
		if serr != nil {
			reply = reply.and("its share could not be removed: " + accountFault(serr))
		}
	}
	return reply, err
}

func loginInUse(fleets []fleetAccounts, a harness.Account) error {
	label := state.AccountLabel(a.Harness, a.Name)
	for _, f := range fleets {
		if f.err != nil {
			return fmt.Errorf("%w: fleet %s cannot be read, so Hand cannot tell whether a worker uses %s", state.ErrConflict, f.name, label)
		}
		for _, busy := range f.busy {
			if busy.harness == a.Harness && busy.account == a.Name {
				return fmt.Errorf("%w: %s of fleet %s uses %s; stop it first", state.ErrConflict, busy.ref, f.name, label)
			}
		}
		for _, u := range f.uses(a.Harness, a.Name) {
			switch {
			case u.Project != "":
				return fmt.Errorf("%w: project %s of fleet %s starts new work on %s; choose another account for it first", state.ErrConflict, u.Project, f.name, label)
			case !u.Spare:
				return fmt.Errorf("%w: fleet %s starts new work on %s; choose another account for it first", state.ErrConflict, f.name, label)
			case !f.own:
				return fmt.Errorf("%w: %s is the spare account of fleet %s; turn it off there first", state.ErrConflict, label, f.name)
			}
		}
	}
	return nil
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
	if project == "" {
		spare, err := b.st.AccountSpare(ctx, harnessName)
		if err != nil {
			return err
		}
		if spare != "" && spare == cmp.Or(name, state.DefaultAccount) {
			return fmt.Errorf("%w: %s (%s) is the spare account of this fleet; turn the spare off first", state.ErrConflict, harnessName, spare)
		}
	}
	if name != "" && name != state.DefaultAccount {
		release, err := harness.HoldAccounts(b.o.Harness.Getenv)
		if err != nil {
			return err
		}
		defer release()
		listed, err := harness.LoadAccounts(b.o.Harness.Getenv)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(listed, func(a harness.Account) bool { return a.Harness == harnessName && a.Name == name }) {
			return fmt.Errorf("%w: accounts.json has no %s account %q", state.ErrNotFound, harnessName, name)
		}
	}
	_, err := b.st.SetAccountDefault(ctx, project, harnessName, name)
	return err
}
