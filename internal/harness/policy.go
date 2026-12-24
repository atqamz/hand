package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/inbox"
	"github.com/atqamz/hand/internal/lazy"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

const PolicyFile = "routing.json"

const DefaultRolloverTokens = 300000

const DefaultAnswerWithin = 60 * time.Second

type Span time.Duration

func (s Span) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(s).String())
}

func (s *Span) UnmarshalJSON(b []byte) error {
	var text string
	if err := json.Unmarshal(b, &text); err != nil {
		return fmt.Errorf("supervisor.answer_within must be a duration string like \"60s\"")
	}
	d, err := time.ParseDuration(text)
	if err != nil || d < 5*time.Second || d > time.Hour {
		return fmt.Errorf("supervisor.answer_within is %q; give a duration from 5s to 1h, like \"60s\"", text)
	}
	*s = Span(d)
	return nil
}

type Policy struct {
	Removed    json.RawMessage `json:"profiles,omitempty"`
	Notify     []string        `json:"notify,omitzero"`
	Stall      Stall           `json:"stall,omitzero"`
	Inbox      Inbox           `json:"inbox,omitzero"`
	Retention  Retention       `json:"retention,omitzero"`
	Slots      map[string]int  `json:"slots,omitempty"`
	Supervisor struct {
		Autoresume     bool  `json:"autoresume"`
		RolloverTokens int64 `json:"rollover_tokens"`
		AnswerWithin   Span  `json:"answer_within,omitzero"`
		Interrupt      bool  `json:"interrupt,omitempty"`
	} `json:"supervisor,omitzero"`
	Worker struct {
		CompactPercent int   `json:"compact_percent,omitempty"`
		CompactTokens  int64 `json:"compact_tokens,omitempty"`
		MinFreeMiB     int64 `json:"min_free_mib,omitempty"`
		Display        *bool `json:"display,omitempty"`
	} `json:"worker,omitzero"`
}

var StarterPolicy = Policy{}

type Stall struct {
	Off          bool
	After, Every time.Duration
}

var DefaultStall = Stall{After: 20 * time.Minute, Every: time.Hour}

const stallForm = `stall must be "off" or {"after": "20m", "every": "60m"}`

func (s *Stall) UnmarshalJSON(b []byte) error {
	var word string
	if json.Unmarshal(b, &word) == nil {
		if word != "off" {
			return errors.New(stallForm)
		}
		*s = Stall{Off: true}
		return nil
	}
	var raw struct {
		After *string `json:"after"`
		Every *string `json:"every"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("%s: %w", stallForm, err)
	}
	*s = DefaultStall
	if err := stallDelay(&s.After, "after", raw.After); err != nil {
		return err
	}
	return stallDelay(&s.Every, "every", raw.Every)
}

func stallDelay(to *time.Duration, name string, text *string) error {
	if text == nil {
		return nil
	}
	d, err := time.ParseDuration(*text)
	if err != nil || d < time.Minute || d > 24*time.Hour {
		return fmt.Errorf("stall.%s is %q; give a duration from 1m to 24h, like \"20m\"", name, *text)
	}
	*to = d
	return nil
}

func (s Stall) Delay(n int) time.Duration {
	d := s.After
	for range n {
		d = min(2*d, s.Every)
	}
	return d
}

type Inbox struct{ Keep time.Duration }

const inboxForm = `inbox must be "off" or {"keep": "30d"}`

func (i *Inbox) UnmarshalJSON(b []byte) error {
	var word string
	if json.Unmarshal(b, &word) == nil {
		if word != "off" {
			return errors.New(inboxForm)
		}
		*i = Inbox{}
		return nil
	}
	var raw struct {
		Keep *string `json:"keep"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("%s: %w", inboxForm, err)
	}
	*i = Inbox{}
	if raw.Keep == nil || *raw.Keep == "off" {
		return nil
	}
	keep, ok := inbox.ParseAge(*raw.Keep)
	if !ok {
		return fmt.Errorf("inbox.keep is %q; give \"off\" or days from 1d to 9999d, like \"30d\"", *raw.Keep)
	}
	i.Keep = keep
	return nil
}

type Retention struct {
	Worktrees time.Duration
	WarnSize  int64
	WarnDays  time.Duration
}

var DefaultRetention = Retention{Worktrees: 7 * 24 * time.Hour, WarnSize: 20 << 30, WarnDays: 30 * 24 * time.Hour}

const retentionForm = `retention must be "off" or {"worktrees": "7d", "warn_size": "20GB", "warn_days": "30d"}, each value or "off"`

var sizeText = lazy.MustCompile(`^([1-9][0-9]{0,5})(MB|GB|TB)$`)

func (r *Retention) UnmarshalJSON(b []byte) error {
	var word string
	if json.Unmarshal(b, &word) == nil {
		if word != "off" {
			return errors.New(retentionForm)
		}
		*r = Retention{}
		return nil
	}
	var raw struct {
		Worktrees *string `json:"worktrees"`
		WarnSize  *string `json:"warn_size"`
		WarnDays  *string `json:"warn_days"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("%s: %w", retentionForm, err)
	}
	*r = DefaultRetention
	for _, f := range []struct {
		name string
		text *string
		to   *time.Duration
	}{{"worktrees", raw.Worktrees, &r.Worktrees}, {"warn_days", raw.WarnDays, &r.WarnDays}} {
		if f.text == nil {
			continue
		}
		*f.to = 0
		if *f.text == "off" {
			continue
		}
		d, ok := inbox.ParseAge(*f.text)
		if !ok {
			return fmt.Errorf("retention.%s is %q; give \"off\" or days from 1d to 9999d, like \"7d\"", f.name, *f.text)
		}
		*f.to = d
	}
	if raw.WarnSize != nil {
		r.WarnSize = 0
		if *raw.WarnSize != "off" {
			m := sizeText.FindStringSubmatch(*raw.WarnSize)
			if m == nil {
				return fmt.Errorf("retention.warn_size is %q; give \"off\" or a size in MB, GB or TB, like \"20GB\"", *raw.WarnSize)
			}
			n, _ := strconv.ParseInt(m[1], 10, 64)
			r.WarnSize = n << map[string]int{"MB": 20, "GB": 30, "TB": 40}[m[2]]
		}
	}
	return nil
}

func LoadPolicy(home string) (Policy, error) {
	path := filepath.Join(home, PolicyFile)
	init := "`hand init " + toon.ShellWord(home) + "`"
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Policy{}, fmt.Errorf("%w: no routing policy at %s; run %s to write a starter (%w)", state.ErrInvalid, path, init, fs.ErrNotExist)
	}
	if err != nil {
		return Policy{}, err
	}
	p := Policy{Stall: DefaultStall, Retention: DefaultRetention}
	p.Supervisor.RolloverTokens = DefaultRolloverTokens
	p.Supervisor.AnswerWithin = Span(DefaultAnswerWithin)
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); errors.Is(err, io.EOF) {
		return Policy{}, fmt.Errorf("%w: %s is empty; delete it and run %s to write a new one", state.ErrInvalid, path, init)
	} else if errors.Is(err, io.ErrUnexpectedEOF) {
		return Policy{}, fmt.Errorf("%w: %s is cut short: its JSON stops in the middle; finish it, or delete it and run %s to write a new one", state.ErrInvalid, path, init)
	} else if err != nil {
		return Policy{}, fmt.Errorf("%w: %s: %v", state.ErrInvalid, path, err)
	}
	if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return Policy{}, fmt.Errorf("%w: %s holds data after the policy", state.ErrInvalid, path)
	}
	if p.Supervisor.RolloverTokens < 0 {
		return Policy{}, fmt.Errorf("%w: %s: supervisor.rollover_tokens is %d; give a token count, or 0 to turn the rollover off", state.ErrInvalid, path, p.Supervisor.RolloverTokens)
	}
	if p.Worker.CompactPercent < 0 || p.Worker.CompactPercent > 100 {
		return Policy{}, fmt.Errorf("%w: %s: worker.compact_percent is %d; give a percentage from 0 to 100 (0 is off), or leave it out", state.ErrInvalid, path, p.Worker.CompactPercent)
	}
	if p.Worker.CompactTokens != 0 && p.Worker.CompactTokens < MinCompactTokens {
		return Policy{}, fmt.Errorf("%w: %s: worker.compact_tokens is %d; give a token count of %d or more (a lower one would compact a worker again and again), or leave it out", state.ErrInvalid, path, p.Worker.CompactTokens, MinCompactTokens)
	}
	if p.Worker.CompactPercent != 0 && p.Worker.CompactTokens != 0 {
		return Policy{}, fmt.Errorf("%w: %s: worker.compact_percent and worker.compact_tokens are both set; keep one", state.ErrInvalid, path)
	}
	if p.Worker.MinFreeMiB < 0 {
		return Policy{}, fmt.Errorf("%w: %s: worker.min_free_mib is %d; give a memory size in MiB (0 is off), or leave it out", state.ErrInvalid, path, p.Worker.MinFreeMiB)
	}
	slotNames := make([]string, 0, len(p.Slots))
	for name := range p.Slots {
		slotNames = append(slotNames, name)
	}
	sort.Strings(slotNames)
	for _, name := range slotNames {
		if !state.ValidProjectName(name) {
			return Policy{}, fmt.Errorf("%w: %s: slots key %q must match %s and not name a Windows device", state.ErrInvalid, path, name, `^[a-z0-9][a-z0-9-]{0,63}$`)
		}
		if p.Slots[name] < 1 {
			return Policy{}, fmt.Errorf("%w: %s: slots.%s is %d; give a whole number of places, 1 or more, or leave the slot out", state.ErrInvalid, path, name, p.Slots[name])
		}
	}
	if p.Removed != nil {
		return Policy{}, fmt.Errorf("%w: %s: \"profiles\" was removed; delete the key and start workers with --harness, --model and --effort (see docs/update.md)", state.ErrInvalid, path)
	}
	return p, nil
}

const MCPNone = state.MCPNone

var ErrNoSet = errors.New("no set")

func ResolveMCP(flag, typeSet, projectSet, fleetSet string) (set, source string) {
	for _, l := range []struct{ set, source string }{{flag, "flag"}, {typeSet, "type"}, {projectSet, "project"}, {fleetSet, "fleet"}} {
		if l.set != "" {
			return l.set, l.source
		}
	}
	return "", ""
}

func MCPDefault(home, set string) (string, error) {
	if set == MCPNone {
		return "", nil
	}
	if !state.ValidProjectName(set) {
		return "", fmt.Errorf("%w: mcp default %q must be a set name or %s", state.ErrInvalid, set, MCPNone)
	}
	if _, err := os.Stat(filepath.Join(home, "mcp", set+".json")); errors.Is(err, fs.ErrNotExist) {
		return "", ErrNoSet
	} else if err != nil {
		return "", fmt.Errorf("%w: mcp default %s: cannot read set mcp/%s.json: %v", state.ErrInvalid, set, set, err)
	}
	return MCPPath(home, filepath.Join("mcp", set+".json"))
}

func MCPFlag(home, value string) (string, error) {
	switch {
	case value == "" || value == MCPNone:
		return "", nil
	case state.ValidProjectName(value):
		return MCPSet(home, value)
	}
	return MCPPath(home, value)
}

func MCPSet(home, name string) (string, error) {
	file := filepath.Join("mcp", name+".json")
	if _, err := os.Stat(filepath.Join(home, file)); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: --mcp %s: no set %s (a path like mcp.json is also accepted)", state.ErrInvalid, name, filepath.ToSlash(file))
	} else if err != nil {
		return "", fmt.Errorf("%w: --mcp %s: cannot read set %s: %v", state.ErrInvalid, name, filepath.ToSlash(file), err)
	}
	return MCPPath(home, file)
}

func MCPSetName(home, path string) string {
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(realHome, path)
	if err != nil || filepath.Dir(rel) != "mcp" {
		return ""
	}
	name, ok := strings.CutSuffix(filepath.Base(rel), ".json")
	if !ok || name == MCPNone || !state.ValidProjectName(name) {
		return ""
	}
	return name
}

func MCPPath(home, file string) (string, error) {
	if file == "" {
		return "", nil
	}
	if !filepath.IsLocal(file) {
		return "", fmt.Errorf("%w: --mcp %q must be a path inside the fleet home, like \"mcp.json\"", state.ErrInvalid, file)
	}
	path := filepath.Join(home, file)
	notFile := fmt.Errorf("%w: mcp file %s is not a file; create it or fix --mcp", state.ErrInvalid, path)
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", fmt.Errorf("%w: %v", state.ErrInvalid, err)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", notFile
	}
	rel, err := filepath.Rel(realHome, real)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: mcp file %s resolves to %s, outside the fleet home", state.ErrInvalid, path, real)
	}
	if underDir(real, fleet.Scratch(realHome)) {
		return "", fmt.Errorf("%w: mcp file %s resolves into scratch/, which workers write; keep the file elsewhere in the fleet home", state.ErrInvalid, path)
	}
	if info, err := os.Stat(real); err != nil || !info.Mode().IsRegular() {
		return "", notFile
	}
	return real, nil
}

func underDir(path, dir string) bool {
	root, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for p := filepath.Dir(path); ; p = filepath.Dir(p) {
		if info, err := os.Stat(p); err == nil && os.SameFile(info, root) {
			return true
		}
		if p == filepath.Dir(p) {
			return false
		}
	}
}

func WriteStarterPolicy(home string) (bool, error) {
	b, err := json.MarshalIndent(StarterPolicy, "", "  ")
	if err != nil {
		return false, err
	}
	path := filepath.Join(home, PolicyFile)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, werr := f.Write(append(b, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return false, errors.Join(werr, os.Remove(path))
	}
	return true, nil
}
