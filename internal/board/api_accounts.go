package board

import (
	"cmp"
	"context"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/budget"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

type APIShare struct {
	Harness string   `json:"harness"`
	Account string   `json:"account"`
	Known   bool     `json:"known"`
	Held    bool     `json:"held"`
	Used    int      `json:"used"`
	Open    int      `json:"open"`
	Opens   string   `json:"opens,omitempty"`
	Spare   string   `json:"spare,omitempty"`
	Stopped []string `json:"stopped"`
}

type APIAccounts struct {
	Accounts []APIAccount `json:"accounts"`
	Own      string       `json:"own"`
	Spare    string       `json:"spare"`
	Problem  string       `json:"problem,omitempty"`
	Note     string       `json:"note,omitempty"`
}

type APIAccount struct {
	Harness  string  `json:"harness"`
	Name     string  `json:"name"`
	Daily    float64 `json:"daily"`
	Unlisted bool    `json:"unlisted,omitempty"`
}

type apiShareBody struct {
	Harness string  `json:"harness"`
	Account string  `json:"account"`
	Daily   float64 `json:"daily"`
	Off     bool    `json:"off"`
}

type apiSpareBody struct {
	Harness string  `json:"harness"`
	Account *string `json:"account"`
}

func accountFault(err error) string {
	msg := err.Error()
	for _, kind := range []error{state.ErrInvalid, state.ErrNotFound, state.ErrConflict} {
		msg = strings.TrimPrefix(msg, kind.Error()+": ")
	}
	return Scrub(msg)
}

func (b *Board) apiShares(ctx context.Context) (shares []APIShare, fault string, err error) {
	shares = []APIShare{}
	getenv := b.o.Harness.Getenv
	if getenv == nil {
		return shares, "", nil
	}
	all, err := budget.Shares(getenv, b.now())
	if err != nil {
		return shares, accountFault(err), nil
	}
	if len(all) == 0 {
		return shares, "", nil
	}
	listed, err := harness.LoadAccounts(getenv)
	if err != nil {
		return shares, accountFault(err), nil
	}
	for _, s := range all {
		if s.Unlisted {
			continue
		}
		item := APIShare{Harness: s.Harness, Account: s.Account, Known: s.Known, Held: s.Held, Used: budget.Percent(s.Used), Open: budget.Percent(s.Open), Stopped: []string{}}
		if s.Held {
			item.Opens = s.Opens.UTC().Format(time.RFC3339)
			waits, err := b.st.ShareWaits(ctx, s.Harness, s.Account)
			if err != nil {
				return nil, "", err
			}
			item.Stopped = append(item.Stopped, waits...)
		}
		shares = append(shares, item)
	}
	if err := b.nameSpare(ctx, shares, listed); err != nil {
		return nil, "", err
	}
	return shares, "", nil
}

func (b *Board) nameSpare(ctx context.Context, shares []APIShare, listed []harness.Account) error {
	spare, err := b.st.AccountSpare(ctx, budget.Harness)
	if err != nil || spare == "" {
		return err
	}
	defaults, err := b.st.AccountDefaults(ctx)
	if err != nil {
		return err
	}
	own := cmp.Or(defaults.Named("", budget.Harness), state.DefaultAccount)
	i := slices.IndexFunc(shares, func(s APIShare) bool { return s.Account == own && s.Held && s.Used < 100 })
	if i < 0 || slices.ContainsFunc(shares, func(s APIShare) bool { return s.Account == spare && s.Held }) {
		return nil
	}
	if spare != state.DefaultAccount && !slices.ContainsFunc(listed, func(a harness.Account) bool { return a.Harness == budget.Harness && a.Name == spare }) {
		return nil
	}
	root, err := fleet.LookupRoot(b.o.Harness.Getenv)
	if err != nil {
		return err
	}
	week, known, err := budget.Read(root, spare, b.now())
	if err != nil || known && week.Used >= 100 {
		return err
	}
	for _, name := range []string{own, spare} {
		if _, limited, err := b.st.ActiveLimit(ctx, budget.Harness, name); err != nil || limited {
			return err
		}
	}
	shares[i].Spare = spare
	return nil
}

func (b *Board) apiAccountsData(ctx context.Context) (APIAccounts, error) {
	defaults, err := b.st.AccountDefaults(ctx)
	if err != nil {
		return APIAccounts{}, err
	}
	out := APIAccounts{
		Accounts: []APIAccount{{Harness: budget.Harness, Name: state.DefaultAccount}},
		Own:      cmp.Or(defaults.Named("", budget.Harness), state.DefaultAccount),
	}
	if out.Spare, err = b.st.AccountSpare(ctx, budget.Harness); err != nil {
		return APIAccounts{}, err
	}
	if runtime.GOOS == "windows" {
		out.Note = "On Windows Hand gets no usage numbers from Claude, so a share holds nothing there."
	}
	getenv := b.o.Harness.Getenv
	if getenv == nil {
		return out, nil
	}
	listed, listFault := harness.LoadAccounts(getenv)
	if listFault != nil {
		out.Problem = accountFault(listFault)
	} else {
		for _, a := range listed {
			if a.Harness == budget.Harness {
				out.Accounts = append(out.Accounts, APIAccount{Harness: a.Harness, Name: a.Name})
			}
		}
		slices.SortFunc(out.Accounts[1:], func(a, b APIAccount) int { return cmp.Compare(a.Name, b.Name) })
	}
	entries, err := budget.Load(getenv)
	if err != nil {
		out.Problem = accountFault(err)
	}
	for _, e := range entries {
		i := slices.IndexFunc(out.Accounts, func(a APIAccount) bool { return a.Harness == e.Harness && a.Name == e.Account })
		if i < 0 {
			i = len(out.Accounts)
			out.Accounts = append(out.Accounts, APIAccount{Harness: e.Harness, Name: e.Account, Unlisted: listFault == nil})
		}
		out.Accounts[i].Daily = e.Daily
	}
	return out, nil
}

func (b *Board) apiAccounts(w http.ResponseWriter, r *http.Request) {
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	data, err := b.apiAccountsData(r.Context())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, since, data)
}

func (b *Board) apiAccountsHost(w http.ResponseWriter, r *http.Request) bool {
	return b.apiAccountsControl(w, r, "change a share or the spare account")
}

func (b *Board) apiAccountsControl(w http.ResponseWriter, r *http.Request, what string) bool {
	if !b.apiCSRF(w, r) || !b.apiHostOnly(w, r, what) {
		return false
	}
	if b.o.Control == nil || b.o.Harness.Getenv == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the board's controls are off")
		return false
	}
	return true
}

func (b *Board) apiHostOnly(w http.ResponseWriter, r *http.Request, what string) bool {
	if s, _ := r.Context().Value(sessionKey{}).(session); s.Device != nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "a paired Companion cannot "+what+"; use the Hand window on the host")
		return false
	}
	return true
}

func (b *Board) apiAccountsChanged(w http.ResponseWriter, ctx context.Context, receipt string, err error) {
	b.apiAccountsReply(w, ctx, apiReply{receipt: receipt}, err, func() (any, error) { return b.apiAccountsData(ctx) })
}

func (b *Board) apiAccountsReply(w http.ResponseWriter, ctx context.Context, reply apiReply, err error, data func() (any, error)) {
	if err != nil {
		status, _ := failure(err)
		b.apiFail(w, status, apiCode(status), accountFault(err))
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiMutationOK(w, f, ctx, reply, "the change was saved, but could not be read back", data)
}

func (b *Board) apiAccountShare(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"harness": "claude", "account": "default", "daily": 20}, or "off": true in place of "daily"`
	var in apiShareBody
	if !b.apiAccountsHost(w, r) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if in.Account == "" || in.Off && in.Daily != 0 {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	getenv, label := b.o.Harness.Getenv, in.Harness+" ("+in.Account+")"
	if in.Off {
		b.apiAccountsChanged(w, r.Context(), label+" has no share now", budget.Remove(getenv, in.Harness, in.Account))
		return
	}
	receipt := label + " opens " + strconv.FormatFloat(in.Daily, 'f', -1, 64) + "% of its week each workday"
	b.apiAccountsChanged(w, r.Context(), receipt, budget.Set(getenv, in.Harness, in.Account, in.Daily))
}

func (b *Board) apiAccountSpare(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"harness": "claude", "account": "side"}, with "" as the account to turn the spare off`
	var in apiSpareBody
	if !b.apiAccountsHost(w, r) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if in.Account == nil {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	_, err := budget.SetSpare(r.Context(), b.o.Harness.Getenv, b.st, in.Harness, *in.Account)
	receipt := "The spare account of this fleet is " + in.Harness + " (" + *in.Account + ")"
	if *in.Account == "" {
		receipt = "The spare account of this fleet is off"
	}
	b.apiAccountsChanged(w, r.Context(), receipt, err)
}
