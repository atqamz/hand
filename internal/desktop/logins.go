package desktop

import (
	"context"
	"errors"
	"slices"
)

type Logins struct {
	Accounts []Login `json:"accounts"`
	Problem  string  `json:"problem,omitempty"`
}

type Login struct {
	Harness  string     `json:"harness"`
	Name     string     `json:"name"`
	Folder   string     `json:"folder,omitempty"`
	State    string     `json:"state"`
	Why      string     `json:"why,omitempty"`
	Unlisted bool       `json:"unlisted,omitempty"`
	Uses     []LoginUse `json:"uses"`
}

type LoginUse struct {
	Fleet   string `json:"fleet"`
	Project string `json:"project,omitempty"`
	Spare   bool   `json:"spare,omitempty"`
}

var (
	errNoLogins     = errors.New("this board does not list the sign-ins; update hand and restart the board")
	errLoginsPaired = errors.New("a paired Companion cannot see the accounts of this computer; use the Hand window on the host")
)

func loginsFeature(ctx context.Context, read ReadModel, fleet string) error {
	if fs, err := read.Features(ctx, fleet); err == nil && !slices.Contains(fs, "account_logins") {
		return errNoLogins
	}
	return nil
}

func (c *HTTPClient) Logins(ctx context.Context, fleet string) (Logins, error) {
	var out Logins
	if c.Paired {
		return out, errLoginsPaired
	}
	_, err := c.get(context.WithValue(ctx, longWait{}, true), fleet, "/accounts/logins", &out)
	return out, err
}

func (r *Router) Logins(ctx context.Context, fleet string) (Logins, error) {
	return route(r, fleet, func(m ReadModel) (Logins, error) { return m.Logins(ctx, fleet) })
}
