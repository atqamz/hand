package desktop

import (
	"context"
	"errors"
	"slices"
)

type Logins struct {
	Accounts []Login       `json:"accounts"`
	Projects []string      `json:"projects"`
	Defaults []LoginChoice `json:"defaults"`
	Problem  string        `json:"problem,omitempty"`
	Receipt  string        `json:"-"`
	Warn     string        `json:"-"`
}

type Login struct {
	Harness  string     `json:"harness"`
	Name     string     `json:"name"`
	Folder   string     `json:"folder,omitempty"`
	State    string     `json:"state"`
	Why      string     `json:"why,omitempty"`
	Unlisted bool       `json:"unlisted,omitempty"`
	Uses     []LoginUse `json:"uses"`
	Lacks    []string   `json:"lacks,omitempty"`
	Machine  string     `json:"-"`
}

type LoginUse struct {
	Fleet   string `json:"fleet"`
	Project string `json:"project,omitempty"`
	Spare   bool   `json:"spare,omitempty"`
}

type LoginChoice struct {
	Harness string `json:"harness"`
	Project string `json:"project,omitempty"`
	Account string `json:"account"`
}

type LoginChange struct {
	Verb    string
	Harness string
	Account string
	Project string
	SignOut bool
	Machine string
}

const (
	loginAdd     = "add"
	loginRemove  = "remove"
	loginCheck   = "check"
	loginDefault = "default"
)

var (
	errNoLogins     = errors.New("this board does not list the sign-ins; update hand and restart the board")
	errLoginsPaired = errors.New("a paired Companion cannot see or change the accounts of this computer; use the Hand window on the host")
)

func loginsFeatures(ctx context.Context, read ReadModel, fleet string) ([]string, error) {
	fs, err := read.Features(ctx, fleet)
	if err != nil {
		return nil, nil
	}
	if !slices.Contains(fs, "account_logins") {
		return []string{}, errNoLogins
	}
	return fs, nil
}

func (c *HTTPClient) Logins(ctx context.Context, fleet string) (Logins, error) {
	var out Logins
	if c.Paired {
		return out, errLoginsPaired
	}
	_, err := c.get(context.WithValue(ctx, longWait{}, true), fleet, "/accounts/logins", &out)
	return out, err
}

func (c *HTTPClient) LoginsRun(ctx context.Context, fleet string, ch LoginChange) (Logins, error) {
	var out Logins
	if c.Paired {
		return out, errLoginsPaired
	}
	body := map[string]any{"harness": ch.Harness, "account": ch.Account}
	if ch.Verb == loginCheck {
		body = map[string]any{}
	}
	if ch.Machine != "" {
		body["machine"] = ch.Machine
	}
	if ch.Project != "" {
		body["project"] = ch.Project
	}
	if ch.SignOut {
		body["sign_out"] = true
	}
	if ch.Verb != loginDefault {
		ctx = context.WithValue(ctx, longWait{}, true)
	}
	env, err := c.post(ctx, fleet, "/accounts/"+ch.Verb, body, &out)
	out.Receipt, out.Warn = env.Receipt, env.Warn
	return out, err
}

func (r *Router) Logins(ctx context.Context, fleet string) (Logins, error) {
	return route(r, fleet, func(m ReadModel) (Logins, error) { return m.Logins(ctx, fleet) })
}

func (r *Router) LoginsRun(ctx context.Context, fleet string, ch LoginChange) (Logins, error) {
	return route(r, fleet, func(m ReadModel) (Logins, error) { return m.LoginsRun(ctx, fleet, ch) })
}
