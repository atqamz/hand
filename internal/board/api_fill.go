package board

import (
	"net/http"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

type APIFill struct {
	Status      string             `json:"status"`
	Harness     string             `json:"harness"`
	Account     string             `json:"account"`
	Folder      string             `json:"folder"`
	From        string             `json:"from"`
	Files       []harness.FillFile `json:"files"`
	Deny        []harness.FillRule `json:"deny"`
	Ask         []harness.FillRule `json:"ask"`
	Hooks       []harness.FillHook `json:"hooks"`
	Attribution *harness.FillRule  `json:"attribution,omitempty"`
	LeftOut     []string           `json:"left_out"`
}

func (b *Board) apiAccountFill(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"harness": "claude", "account": "work"}, with "apply": true to write what the plan marks as new`
	var in struct {
		Harness string `json:"harness"`
		Account string `json:"account"`
		Apply   bool   `json:"apply"`
	}
	if !b.apiAccountsControl(w, r, loginsWhat) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if harness.AccountVar(in.Harness) == "" || in.Account == "" || in.Account == state.DefaultAccount {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	data, reply, err := fillLogin(b.o.Harness.Getenv, in.Harness, in.Account, in.Apply)
	b.apiAccountsReply(w, r.Context(), reply, err, func() (any, error) { return data, nil })
}

func fillLogin(getenv func(string) string, harnessName, account string, apply bool) (APIFill, apiReply, error) {
	a, release, err := harness.HoldSignIn(getenv, harnessName, account)
	if err != nil {
		return APIFill{}, apiReply{}, err
	}
	defer release()
	f, err := harness.PlanFill(getenv, a)
	if err != nil {
		return APIFill{}, apiReply{}, err
	}
	status, failed := f.Run(apply)
	out := APIFill{Status: status, Harness: a.Harness, Account: a.Name, Folder: a.Folder, From: f.From, Files: f.ShownFiles(),
		Deny: append([]harness.FillRule{}, f.Deny...), Ask: append([]harness.FillRule{}, f.Ask...),
		Hooks: append([]harness.FillHook{}, f.Hooks...), LeftOut: append([]string{}, f.LeftOut...)}
	if f.Attribution.Rule != "" {
		out.Attribution = &f.Attribution
	}
	reply := apiReply{}
	if status == "filled" || status == "partly filled" {
		reply.receipt = state.AccountLabel(a.Harness, a.Name) + " is " + status + "; restart a running session of it so that it loads all of it"
	}
	if failed != nil {
		reply.warn = accountFault(failed)
	}
	return out, reply, nil
}
