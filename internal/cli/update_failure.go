package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/update"
)

const (
	updateFailedFile = "update.failed"
	updateTellRuns   = 3
	updateTellAfter  = 6 * time.Hour
)

var errSteps = errors.New("update: some steps failed; run the help lines")

type updateFailure struct {
	Since  time.Time    `json:"since,omitzero"`
	At     time.Time    `json:"at,omitzero"`
	Reason string       `json:"reason,omitempty"`
	Runs   int          `json:"runs,omitempty"`
	Told   bool         `json:"told,omitempty"`
	Steps  []updateStep `json:"steps,omitempty"`
}

type updateStep struct {
	Name string    `json:"name"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	Told bool      `json:"told,omitempty"`
}

func (f updateFailure) String() string {
	var parts []string
	if f.Reason != "" {
		parts = append(parts, "failed at "+f.At.Format(time.RFC3339)+": "+f.Reason)
	}
	for _, s := range f.Steps {
		parts = append(parts, "has had a failed step since "+s.At.Format(time.RFC3339)+": "+s.Text)
	}
	return strings.Join(parts, "; ")
}

func (f *updateFailure) addSteps(rep update.Report, now time.Time) {
	for i, text := range rep.Failures {
		text = oneLine(text)
		name, _, _ := strings.Cut(text, " (")
		if i < len(rep.Steps) && rep.Steps[i] != "" {
			name = rep.Steps[i]
		}
		if j := slices.IndexFunc(f.Steps, func(s updateStep) bool { return s.Name == name }); j >= 0 {
			f.Steps[j].Text = text
		} else {
			f.Steps = append(f.Steps, updateStep{Name: name, Text: text, At: now})
		}
	}
}

func readUpdateFailure(root string) (updateFailure, bool) {
	var f updateFailure
	b, err := os.ReadFile(filepath.Join(root, updateFailedFile))
	return f, err == nil && json.Unmarshal(b, &f) == nil
}

func (r *runner) noteUpdate(root string, auto bool, rep update.Report, err error) {
	if errors.Is(err, update.ErrRunning) {
		return
	}
	if !auto {
		if err == nil {
			_ = os.Remove(filepath.Join(root, updateFailedFile))
		}
		return
	}
	f, _ := readUpdateFailure(root)
	now := r.env.Now().UTC()
	if err != nil && !errors.Is(err, errSteps) {
		if f.Runs == 0 {
			f.Since = now
		}
		f.At, f.Reason = now, oneLine(err.Error())
		f.Runs++
	} else {
		f.Since, f.At, f.Reason, f.Runs, f.Told = time.Time{}, time.Time{}, "", 0, false
		if rep.Status == "updated" && !rep.NothingNew || strings.HasSuffix(rep.Desktop, " installed") {
			f.Steps = nil
		}
	}
	f.addSteps(rep, now)
	if f.Reason == "" && len(f.Steps) == 0 {
		_ = os.Remove(filepath.Join(root, updateFailedFile))
		return
	}
	stopped := !f.Told && f.Runs >= updateTellRuns && now.Sub(f.Since) >= updateTellAfter
	var due []int
	for i, s := range f.Steps {
		if !s.Told && now.Sub(s.At) >= updateTellAfter {
			due = append(due, i)
		}
	}
	mark := func(told bool) {
		if stopped {
			f.Told = told
		}
		for _, i := range due {
			f.Steps[i].Told = told
		}
	}
	mark(true)
	if !r.writeUpdateFailure(root, f) || !stopped && len(due) == 0 {
		return
	}
	var text string
	if stopped {
		text = "the hourly update has failed since " + alertTime(f.Since)
	} else {
		text = "a step of the hourly update failed at " + alertTime(f.Steps[due[0]].At) + " and is still open"
	}
	if !r.tellUpdateFailure(root, text+"; run `hand doctor`") {
		mark(false)
		r.writeUpdateFailure(root, f)
	}
}

func alertTime(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04")
}

func (r *runner) writeUpdateFailure(root string, f updateFailure) bool {
	b, err := json.Marshal(f)
	if err == nil {
		err = writeFile(filepath.Join(root, updateFailedFile), string(b))
	}
	if err != nil {
		_, _ = fmt.Fprintf(r.env.Stderr, "update: cannot record the failure: %v\n", err)
	}
	return err == nil
}

func (r *runner) tellUpdateFailure(root, text string) bool {
	entries, err := fleet.List(root)
	if err != nil {
		return false
	}
	ctx := r.ctx()
	clicks, cancel := context.WithCancel(ctx)
	cancel()
	sent := map[string]bool{}
	told := false
	for _, e := range entries {
		if e.Home == "" || e.State != "ok" && !strings.HasPrefix(e.State, "unreadable: ") {
			continue
		}
		w := &watcher{r: updateRunner(r, root, e), clickCtx: clicks}
		st, err := state.Open(filepath.Join(e.Home, "hand.db"), r.env.Now)
		if err == nil {
			w.st = st
			if err = st.RecordAlert(ctx, "update.failed", "update", text, ""); err == nil {
				told = true
			}
		}
		if err != nil {
			_, _ = fmt.Fprintf(r.env.Stderr, "alert feed: %v\n", err)
		}
		p, _ := harness.LoadPolicy(e.Home)
		if command := strings.Join(p.Notify, "\x00"); !sent[command] {
			sent[command] = true
			w.send(ctx, "update.failed", "update", text)
			w.pending.Wait()
			told = told || w.took.Load()
		}
		if st != nil {
			_ = st.Close()
		}
	}
	return told
}

func (r *runner) doctorUpdate(c *checks, root string) {
	if f, failed := readUpdateFailure(root); failed {
		c.add("update", "warn", "the hourly update "+f.String()+"; run `hand update`")
	}
}
