package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/atqamz/hand/internal/desktop/remote"
	"github.com/atqamz/hand/internal/sidecar"
)

var cookieValue = regexp.MustCompile(`^[1-9][0-9]*\.[0-9a-f]{64}$`)

var refusals = map[string]string{
	"wrong_code":      "The host does not know this code. Run `hand runner link` on the host again.",
	"code_expired":    "This link has expired. Run `hand runner link` on the host again.",
	"code_used":       "This link was used already. Run `hand runner link` on the host again.",
	"codes_cancelled": "The host cancelled every code after too many wrong ones. Run `hand runner link` on the host again.",
	"rate_limited":    "Too many wrong codes from this runner. Wait a minute, then try again.",
	"wrong_kind":      "That code is for another kind of device. A runner pairs with the link `hand runner link` prints on the host.",
	"needs_update":    "",
	"bad_name":        "The host refuses this runner name. Use 1 to 40 lowercase letters, digits, dashes or underscores.",
	"conflict":        "",
}

type Dialer func(ctx context.Context, l remote.Link, keyDir string) (addr string, stop func(), err error)

type JoinOptions struct {
	Link    remote.Link
	Name    string
	Version string
	Dir     string
	Dial    Dialer
	HTTP    *http.Client
	Now     func() time.Time
}

type NeedsUpdateError struct{ Message string }

func (e *NeedsUpdateError) Error() string { return e.Message }

type RefusedError struct {
	Code, Message string
}

func (e *RefusedError) Error() string { return e.Message }

func SidecarDialer(resolve func(context.Context) (string, error)) Dialer {
	return func(ctx context.Context, l remote.Link, keyDir string) (string, func(), error) {
		_, statErr := os.Stat(filepath.Join(keyDir, "hand-iroh.key"))
		c, err := sidecar.NewClient(sidecar.ClientOptions{Resolve: resolve, Host: l.Host, KeyDir: keyDir, Dir: filepath.Dir(keyDir), NewKey: statErr != nil, Relay: l.Relay})
		if err != nil {
			return "", nil, err
		}
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); c.Run(runCtx) }()
		stop := func() { cancel(); <-done }
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		deadline := time.NewTimer(30 * time.Second)
		defer deadline.Stop()
		for {
			switch st := c.Status(); {
			case st.Addr != "" && st.ID != "":
				return st.Addr, stop, nil
			case st.State == sidecar.Failed || st.State == sidecar.Stopped:
				stop()
				return "", nil, fmt.Errorf("the connection to the host could not start: %s", st.Reason)
			}
			select {
			case <-ctx.Done():
				stop()
				return "", nil, ctx.Err()
			case <-deadline.C:
				stop()
				return "", nil, errors.New("the connection to the host did not start in 30 s")
			case <-tick.C:
			}
		}
	}
}

func Join(ctx context.Context, o JoinOptions) (Grant, error) {
	l := o.Link
	if err := CheckHost(o.Dir, l.Host); err != nil {
		return Grant{}, err
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return Grant{}, err
	}
	addr, stop, err := o.Dial(ctx, l, filepath.Join(o.Dir, "key"))
	if err != nil {
		return Grant{}, err
	}
	defer stop()
	body, err := json.Marshal(map[string]string{"code": l.Code(), "name": o.Name, "version": o.Version})
	if err != nil {
		return Grant{}, errors.New("the pairing request could not be made")
	}
	hc := o.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 40 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/"+l.Fleet+"/api/v1/runner/pair", bytes.NewReader(body))
	if err != nil {
		return Grant{}, errors.New("the pairing request could not be made")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Grant{}, ctx.Err()
		}
		return Grant{}, errors.New("the host did not answer; check that its Board runs with `--iroh` and try again")
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal(raw, &e)
		switch e.Error.Code {
		case "needs_update":
			return Grant{}, &NeedsUpdateError{Message: "needs update: " + e.Error.Message}
		case "conflict":
			return Grant{}, &RefusedError{Code: "conflict", Message: "The host refused: " + e.Error.Message}
		}
		if msg, ok := refusals[e.Error.Code]; ok && msg != "" {
			return Grant{}, &RefusedError{Code: e.Error.Code, Message: msg}
		}
		if res.StatusCode == http.StatusTooManyRequests {
			return Grant{}, &RefusedError{Code: "rate_limited", Message: refusals["rate_limited"]}
		}
		return Grant{}, &RefusedError{Code: "refused", Message: fmt.Sprintf("The host refused the code (%d). Run `hand runner link` on the host again.", res.StatusCode)}
	}
	var env struct {
		Data struct {
			Runner      string `json:"runner"`
			Fleet       string `json:"fleet"`
			FleetName   string `json:"fleet_name"`
			CookieName  string `json:"cookie_name"`
			CookieValue string `json:"cookie_value"`
			Version     string `json:"version"`
		} `json:"data"`
	}
	d := &env.Data
	if json.Unmarshal(raw, &env) != nil || d.Fleet != l.Fleet || d.Runner != o.Name || d.CookieName != "hand_runner_"+l.Fleet || !cookieValue.MatchString(d.CookieValue) {
		return Grant{}, errors.New("the host's answer is not the runner pairing answer this hand reads; run `hand update` on both machines")
	}
	if d.Version != o.Version {
		return Grant{}, &NeedsUpdateError{Message: fmt.Sprintf("needs update: this runner is hand %s and the host is hand %s; run `hand update` on the older one", o.Version, d.Version)}
	}
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	if err := CheckHost(o.Dir, l.Host); err != nil {
		return Grant{}, fmt.Errorf("the host paired this runner as %q, but %w", d.Runner, err)
	}
	g := Grant{Host: l.Host, Relay: l.Relay, Fleet: l.Fleet, FleetName: d.FleetName, Name: d.Runner, CookieName: d.CookieName, CookieValue: d.CookieValue, Version: d.Version, PairedAt: now().UTC()}
	if err := WriteGrant(o.Dir, g); err != nil {
		return Grant{}, fmt.Errorf("the host paired this runner as %q, but the grant could not be kept: %w; fix that, then run `hand runner link` on the host again and join with a name that is not %q", d.Runner, err, d.Runner)
	}
	return g, nil
}
