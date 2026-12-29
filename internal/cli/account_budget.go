package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/budget"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

const budgetFault = "budget.json has a fault, which `hand account` shows"

func statusLineCommand(exe, root, account string) string {
	return toon.ShellQuote(exe) + " account _statusline --root " + toon.ShellQuote(root) + " --account " + toon.ShellQuote(account)
}

func (r *runner) usageAccount(harnessName, account string) string {
	if harnessName != budget.Harness || runtime.GOOS == "windows" {
		return ""
	}
	entries, err := budget.Load(r.env.Getenv)
	if err != nil {
		r.warn(budgetFault + ", so this start reports no usage")
		return ""
	}
	e, _ := budget.Find(entries, harnessName, account)
	return e.Account
}

func (r *runner) shareLine() string {
	shares, err := budget.Shares(r.env.Getenv, r.env.Now())
	if err != nil {
		return budgetFault
	}
	lines := make([]string, len(shares))
	for i, s := range shares {
		lines[i] = s.String()
	}
	return strings.Join(lines, "; ")
}

const shareAlert = "account.share"

func (w *watcher) nearShare(ctx context.Context) {
	shares, err := budget.Shares(w.r.env.Getenv, w.r.env.Now())
	if err != nil {
		return
	}
	for _, s := range shares {
		if !s.Near() || w.shareWarned[s.Account].Equal(s.Until) {
			continue
		}
		first := true
		if w.notify {
			if first, err = budget.MarkWarned(w.r.root, s); err != nil {
				continue
			}
		}
		if w.shareWarned == nil {
			w.shareWarned = map[string]time.Time{}
		}
		w.shareWarned[s.Account] = s.Until
		if !first {
			continue
		}
		w.alert(ctx, shareAlert, "share:"+s.Harness+":"+s.Account, s.Warning())
	}
}

func (r *runner) accountShares(d *toon.Doc, accounts []harness.Account) (help []string, err error) {
	shares, err := budget.Shares(r.env.Getenv, r.env.Now())
	if err != nil || len(shares) == 0 {
		return nil, err
	}
	path, err := budget.Path(r.env.Getenv)
	if err != nil {
		return nil, err
	}
	d.Field("share_file", path)
	var rows [][]string
	unread := false
	for _, s := range shares {
		rows = append(rows, []string{s.Harness, s.Account, strconv.FormatFloat(s.Daily, 'f', -1, 64) + "%", s.Status()})
		known := s.Account == state.DefaultAccount || slices.ContainsFunc(accounts, func(a harness.Account) bool { return a.Harness == s.Harness && a.Name == s.Account })
		if !known {
			help = append(help, s.Label()+": accounts.json has no such account, so this share does nothing")
		}
		unread = unread || known && !s.Known
	}
	d.Rows("shares", []string{"harness", "name", "workday", "week"}, rows)
	switch {
	case runtime.GOOS == "windows":
		help = append(help, "shares have no reading on Windows: Hand sets no status line there")
	case unread:
		help = append(help, "a reading arrives after the first answer of a Claude session that Hand starts on that account")
	}
	return help, nil
}

func cmdAccountStatusLine(r *runner, args []string) error {
	fs := flags("account _statusline")
	root := fs.String("root", "", "")
	account := fs.String("account", "", "")
	if err := fs.Parse(args); err != nil {
		return usageError{"account _statusline: " + err.Error()}
	}
	environ := r.programEnviron()
	lookup := func(name string) string { return harness.LookupEnv(environ, name) }
	var input []byte
	if r.env.Stdin != nil {
		input, _ = io.ReadAll(io.LimitReader(r.env.Stdin, 1<<20))
	}
	recordUsage(*root, *account, input, r.env.Now())
	command, _ := harness.ClaudeStatusLine(lookup)["command"].(string)
	if command == "" {
		return nil
	}
	c := exec.CommandContext(r.ctx(), "sh", "-c", command)
	c.Env, c.Stdin, c.Stdout, c.Stderr = environ, bytes.NewReader(input), r.env.Stdout, r.env.Stderr
	c.WaitDelay = time.Second
	err := c.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exitStatus{cmp.Or(max(exit.ExitCode(), 0), 1)}
	}
	return err
}

func recordUsage(root, account string, input []byte, now time.Time) {
	var in struct {
		Session string `json:"session_id"`
		Limits  struct {
			Week struct {
				Used  *float64 `json:"used_percentage"`
				Reset *float64 `json:"resets_at"`
			} `json:"seven_day"`
		} `json:"rate_limits"`
	}
	week := &in.Limits.Week
	if !filepath.IsAbs(root) || json.Unmarshal(input, &in) != nil || week.Used == nil || week.Reset == nil {
		return
	}
	_ = budget.Record(root, account, in.Session, budget.Reading{Used: *week.Used, Reset: time.Unix(int64(*week.Reset), 0)}, now)
}
