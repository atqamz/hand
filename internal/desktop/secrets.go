package desktop

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"unicode/utf8"
)

type SecretEntry struct {
	Name       string `json:"name"`
	Note       string `json:"note"`
	Value      string `json:"value"`
	Permission string `json:"permission"`
	LastUse    string `json:"last_use"`
}

type SecretList struct {
	Secrets []SecretEntry `json:"secrets"`
	Problem string        `json:"problem"`
	Receipt string        `json:"-"`
	Warn    string        `json:"-"`
}

type SecretUse struct {
	Ref     string   `json:"ref"`
	Kind    string   `json:"kind"`
	Asked   string   `json:"asked"`
	Who     string   `json:"who"`
	Task    string   `json:"task"`
	Secrets []string `json:"secrets"`
	Command string   `json:"command"`
	Why     string   `json:"why"`
	Answer  string   `json:"answer"`
	State   string   `json:"state"`
	Reason  string   `json:"reason"`
	Exit    *int     `json:"exit"`
	Started string   `json:"started"`
	Ended   string   `json:"ended"`
	Output  bool     `json:"output"`
}

type SecretAsk struct {
	Name string `json:"name"`
}

const (
	secretAdd    = "add"
	secretSet    = "value"
	secretAllow  = "allow"
	secretRemove = "remove"
)

type SecretChange struct {
	Verb       string
	Name       string
	Note       string
	Permission string
	Value      Secret
}

var (
	errSecretPaired = errors.New("a paired Companion cannot change secrets or read their output; use the Hand window on the host")
	errSecretText   = errors.New("a value is UTF-8 text; nothing was sent")
)

func (c *HTTPClient) Secrets(ctx context.Context, fleet string) (SecretList, error) {
	var out SecretList
	_, err := c.get(ctx, fleet, "/secrets", &out)
	return out, err
}

func (c *HTTPClient) SecretHistory(ctx context.Context, fleet, name string) ([]SecretUse, error) {
	var out struct {
		Uses []SecretUse `json:"uses"`
	}
	_, err := c.get(ctx, fleet, "/secret/"+url.PathEscape(name)+"/history", &out)
	return out.Uses, err
}

func (c *HTTPClient) SecretOutput(ctx context.Context, fleet, ref string) (string, error) {
	if c.Paired {
		return "", errSecretPaired
	}
	var out struct {
		Output string `json:"output"`
	}
	_, err := c.post(ctx, fleet, "/use/"+url.PathEscape(ref)+"/output", nil, &out)
	return out.Output, err
}

func (c *HTTPClient) SecretsRun(ctx context.Context, fleet string, ch SecretChange) (SecretList, error) {
	var out SecretList
	if c.Paired {
		return out, errSecretPaired
	}
	value := ch.Value.Reveal()
	if !utf8.ValidString(value) {
		return out, errSecretText
	}
	path, body := "/secrets", map[string]string{"name": ch.Name, "note": ch.Note, "value": value}
	switch ch.Verb {
	case secretSet:
		body = map[string]string{"value": value}
	case secretAllow:
		body = map[string]string{"permission": ch.Permission}
	case secretRemove:
		body = map[string]string{}
	}
	if ch.Verb != secretAdd {
		path = "/secret/" + url.PathEscape(ch.Name) + "/" + ch.Verb
	}
	env, err := c.post(ctx, fleet, path, body, &out)
	out.Receipt, out.Warn = env.Receipt, env.Warn
	return out, err
}

func (c *HTTPClient) SecretCard(ctx context.Context, fleet, ref string, value Secret) (Answered, error) {
	var out Answered
	if c.Paired {
		return out, errSecretPaired
	}
	if !utf8.ValidString(value.Reveal()) {
		return out, errSecretText
	}
	env, err := c.post(ctx, fleet, "/decision/"+url.PathEscape(ref)+"/secret", map[string]string{"value": value.Reveal()}, &out.DecisionDetail)
	out.Receipt, out.Warn = env.Receipt, env.Warn
	return out, err
}

func (r *Router) Secrets(ctx context.Context, fleet string) (SecretList, error) {
	return route(r, fleet, func(m ReadModel) (SecretList, error) { return m.Secrets(ctx, fleet) })
}

func (r *Router) SecretHistory(ctx context.Context, fleet, name string) ([]SecretUse, error) {
	return route(r, fleet, func(m ReadModel) ([]SecretUse, error) { return m.SecretHistory(ctx, fleet, name) })
}

func (r *Router) SecretOutput(ctx context.Context, fleet, ref string) (string, error) {
	return route(r, fleet, func(m ReadModel) (string, error) { return m.SecretOutput(ctx, fleet, ref) })
}

func (r *Router) SecretsRun(ctx context.Context, fleet string, ch SecretChange) (SecretList, error) {
	return route(r, fleet, func(m ReadModel) (SecretList, error) { return m.SecretsRun(ctx, fleet, ch) })
}

func (r *Router) SecretCard(ctx context.Context, fleet, ref string, value Secret) (Answered, error) {
	return route(r, fleet, func(m ReadModel) (Answered, error) { return m.SecretCard(ctx, fleet, ref, value) })
}

var errNoSecrets = errors.New("this board has no secrets endpoints; update hand and restart the board")

func secretsFeature(ctx context.Context, read ReadModel, fleet string) error {
	if fs, err := read.Features(ctx, fleet); err == nil && !slices.Contains(fs, "secrets") {
		return errNoSecrets
	}
	return nil
}
