package desktop

import (
	"context"
	"errors"
	"slices"
)

type Share struct {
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

type Account struct {
	Harness  string  `json:"harness"`
	Name     string  `json:"name"`
	Daily    float64 `json:"daily"`
	Unlisted bool    `json:"unlisted,omitempty"`
}

type Accounts struct {
	Accounts []Account `json:"accounts"`
	Own      string    `json:"own"`
	Spare    string    `json:"spare"`
	Problem  string    `json:"problem,omitempty"`
	Note     string    `json:"note,omitempty"`
	Receipt  string    `json:"-"`
	Warn     string    `json:"-"`
}

const spareHarness = "claude"

type AccountChange struct {
	Spare   bool
	Harness string
	Account string
	Daily   float64
	Off     bool
}

var (
	errNoAccounts     = errors.New("this board has no accounts endpoints; update hand and restart the board")
	errAccountsPaired = errors.New("a paired Companion cannot change a share or the spare account; use the Hand window on the host")
)

func accountsFeature(ctx context.Context, read ReadModel, fleet string) error {
	if fs, err := read.Features(ctx, fleet); err == nil && !slices.Contains(fs, "accounts") {
		return errNoAccounts
	}
	return nil
}

func (c *HTTPClient) Accounts(ctx context.Context, fleet string) (Accounts, error) {
	var out Accounts
	_, err := c.get(ctx, fleet, "/accounts", &out)
	return out, err
}

func (c *HTTPClient) AccountsRun(ctx context.Context, fleet string, ch AccountChange) (Accounts, error) {
	var out Accounts
	if c.Paired {
		return out, errAccountsPaired
	}
	path, body := "/accounts/share", map[string]any{"harness": ch.Harness, "account": ch.Account}
	switch {
	case ch.Spare:
		path = "/accounts/spare"
	case ch.Off:
		body["off"] = true
	default:
		body["daily"] = ch.Daily
	}
	env, err := c.post(ctx, fleet, path, body, &out)
	out.Receipt, out.Warn = env.Receipt, env.Warn
	return out, err
}

func (r *Router) Accounts(ctx context.Context, fleet string) (Accounts, error) {
	return route(r, fleet, func(m ReadModel) (Accounts, error) { return m.Accounts(ctx, fleet) })
}

func (r *Router) AccountsRun(ctx context.Context, fleet string, ch AccountChange) (Accounts, error) {
	return route(r, fleet, func(m ReadModel) (Accounts, error) { return m.AccountsRun(ctx, fleet, ch) })
}
