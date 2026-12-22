package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	grantFile = "grant.json"
	stateFile = "link.json"
)

var endpointID = regexp.MustCompile(`^[0-9a-f]{64}$`)

var ErrHostChanged = errors.New("this fleet is already paired with another host")

type Grant struct {
	Host        string    `json:"host"`
	Relay       string    `json:"relay,omitempty"`
	Fleet       string    `json:"fleet"`
	FleetName   string    `json:"fleet_name"`
	Name        string    `json:"name"`
	CookieName  string    `json:"cookie_name"`
	CookieValue string    `json:"cookie_value"`
	Version     string    `json:"version"`
	PairedAt    time.Time `json:"paired_at"`
}

func (g Grant) String() string { return "runner grant for " + g.Fleet }

func (g Grant) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, g.String()) }

func Dir(root, fleet string) string { return filepath.Join(root, "runner", fleet) }

func ReadGrant(dir string) (Grant, bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, grantFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Grant{}, false, nil
	}
	if err != nil {
		return Grant{}, false, err
	}
	var g Grant
	if err := json.Unmarshal(raw, &g); err != nil {
		return Grant{}, false, fmt.Errorf("the runner grant %s cannot be read: %w", filepath.Join(dir, grantFile), err)
	}
	return g, true, nil
}

func CheckHost(dir, host string) error {
	g, ok, err := ReadGrant(dir)
	if err != nil {
		return err
	}
	if ok && !endpointID.MatchString(g.Host) {
		return fmt.Errorf("the runner grant %s holds no valid host id; a person removes it to pair again", filepath.Join(dir, grantFile))
	}
	if ok && g.Host != host {
		return fmt.Errorf("%w (%s…%s, not %s…%s); a person removes %s to pair with a new host", ErrHostChanged, g.Host[:4], g.Host[len(g.Host)-4:], host[:4], host[len(host)-4:], filepath.Join(dir, grantFile))
	}
	return nil
}

func WriteGrant(dir string, g Grant) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return replaceFile(dir, grantFile, raw)
}

type LinkState struct {
	Link   string    `json:"link"`
	Detail string    `json:"detail,omitempty"`
	Since  time.Time `json:"since"`
}

func ReadLinkState(dir string) (LinkState, bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return LinkState{}, false, nil
	}
	if err != nil {
		return LinkState{}, false, err
	}
	var s LinkState
	if err := json.Unmarshal(raw, &s); err != nil {
		return LinkState{}, false, nil
	}
	return s, true, nil
}

func NoteLinkState(dir, link, detail string, now time.Time) error {
	have, ok, err := ReadLinkState(dir)
	if err != nil {
		return err
	}
	if ok && (have.Link == link && (link == LinkWaiting || have.Detail == detail) || have.Link == LinkRemoved && link == LinkWaiting) {
		return nil
	}
	raw, err := json.Marshal(LinkState{Link: link, Detail: detail, Since: now.UTC()})
	if err != nil {
		return err
	}
	return replaceFile(dir, stateFile, raw)
}

func ClearLinkState(dir string) error {
	err := os.Remove(filepath.Join(dir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func replaceFile(dir, file string, raw []byte) error {
	tmp, err := os.CreateTemp(dir, "."+file+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(dir, file))
}
