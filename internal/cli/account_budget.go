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

const (
	budgetFault = "budget.json has a fault, which `hand account` shows"
	usageFault  = "the usage folder cannot be read, which `hand account` shows"

	shareLineBytes = 400
)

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
	if _, err := budget.Load(r.env.Getenv); err != nil {
		return budgetFault
	}
	shares, err := budget.Shares(r.env.Getenv, r.env.Now())
	if err != nil {
		return usageFault
	}
	shares = slices.DeleteFunc(shares, func(s budget.Share) bool { return s.Unlisted })
	slices.SortStableFunc(shares, func(a, b budget.Share) int {
		switch {
		case a.Held == b.Held:
			return 0
		case a.Held:
			return -1
		}
		return 1
	})
	line, left := "", 0
	for _, s := range shares {
		switch text := s.String(); {
		case line == "":
			line = text
		case left == 0 && len(line)+len(text) < shareLineBytes:
			line += "; " + text
		default:
			left++
		}
	}
	if left > 0 {
		line += "; " + strconv.Itoa(left) + " more in `hand account`"
	}
	return line
}

func (r *runner) shareHold(harnessName, account string) (s budget.Share, held bool, fault error) {
	if harnessName != budget.Harness {
		return budget.Share{}, false, nil
	}
	if _, err := budget.Load(r.env.Getenv); err != nil {
		return budget.Share{}, false, errors.New(strings.TrimPrefix(err.Error(), state.ErrInvalid.Error()+": "))
	}
	s, held, err := budget.Held(r.env.Getenv, harnessName, account, r.env.Now())
	if err != nil {
		r.warn(usageFault + ", so your own share holds nothing")
	}
	return s, held, nil
}

func (w *watcher) share(harnessName, account string) (held bool, err error) {
	_, held, err = budget.Held(w.r.env.Getenv, harnessName, account, w.r.env.Now())
	return held, err
}

func (w *watcher) shareHeld(harnessName, account string) bool {
	held, err := w.share(harnessName, account)
	return held && err == nil
}

func (w *watcher) startsHeld(ctx context.Context, tasks []int64) (bool, error) {
	defaults, err := w.st.AccountDefaults(ctx)
	if err != nil {
		return false, err
	}
	for _, id := range tasks {
		t, err := w.st.Task(ctx, id)
		if err != nil {
			return false, err
		}
		account, source := pickAccount(defaults, t.Project, budget.Harness, "", state.Attempt{})
		own, held, err := budget.Held(w.r.env.Getenv, budget.Harness, account, w.r.env.Now())
		if err != nil || !held {
			return false, nil
		}
		if !fleetsOwn(source) {
			continue
		}
		if spare, err := w.r.spareFor(ctx, w.st, own); err != nil || spare.serves() && !w.spareSignedOut(ctx, spare) {
			return false, err
		}
	}
	return true, nil
}

const spareLookEvery = 10 * time.Minute

type spareLook struct {
	at     time.Time
	folder string
	out    bool
}

func (w *watcher) spareSignedOut(ctx context.Context, s spareAccount) bool {
	if s.folder == "" {
		return false
	}
	if now := w.r.env.Now(); s.folder != w.spareLook.folder || now.Sub(w.spareLook.at) >= spareLookEvery {
		is := w.r.accountState(ctx, harness.Account{Harness: budget.Harness, Name: s.name, Folder: s.folder})
		w.spareLook = spareLook{now, s.folder, is.state == accountSignedOut}
	}
	return w.spareLook.out
}

const shareAlert = "account.share"

func (w *watcher) nearShare(ctx context.Context) {
	shares, err := budget.Shares(w.r.env.Getenv, w.r.env.Now())
	if err != nil {
		return
	}
	for _, s := range shares {
		if s.Unlisted || !s.Near() || budget.SamePiece(w.shareWarned[s.Account], s.Until) {
			continue
		}
		ref, text, stored := "share:"+s.Harness+":"+s.Account, s.Warning(), false
		if w.notify {
			stored, err = budget.Warn(w.r.root, s, func() error {
				return w.st.RecordAlert(ctx, shareAlert, ref, text, w.appURL(ctx, ref))
			})
			if err != nil && !stored {
				w.feedFailed(err)
				continue
			}
		}
		if w.shareWarned == nil {
			w.shareWarned = map[string]time.Time{}
		}
		w.shareWarned[s.Account] = s.Until
		if stored || !w.notify {
			w.say(text)
		}
		if stored {
			w.send(ctx, shareAlert, ref, text)
		}
	}
}

func (r *runner) accountShares(d *toon.Doc) (help []string, err error) {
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
		if s.Unlisted {
			help = append(help, s.Label()+": accounts.json has no such account, so this share does nothing")
		}
		unread = unread || !s.Unlisted && !s.Known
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
