package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	Since    time.Time `json:"since,omitzero"`
	At       time.Time `json:"at,omitzero"`
	Reason   string    `json:"reason,omitempty"`
	Runs     int       `json:"runs,omitempty"`
	Told     bool      `json:"told,omitempty"`
	Step     string    `json:"step,omitempty"`
	StepAt   time.Time `json:"step_at,omitzero"`
	StepTold bool      `json:"step_told,omitempty"`
}

func (f updateFailure) String() string {
	var parts []string
	if f.Reason != "" {
		parts = append(parts, "failed at "+f.At.Format(time.RFC3339)+": "+f.Reason)
	}
	if f.Step != "" {
		parts = append(parts, "has had a failed step since "+f.StepAt.Format(time.RFC3339)+": "+f.Step)
	}
	return strings.Join(parts, "; ")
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
	steps := oneLine(strings.Join(rep.Failures, "; "))
	if err != nil && !errors.Is(err, errSteps) {
		if f.Runs == 0 {
			f.Since = now
		}
		f.At, f.Reason = now, oneLine(err.Error())
		f.Runs++
		switch {
		case steps == "" || steps == f.Step:
		case f.Step == "":
			f.Step, f.StepAt = steps, now
		default:
			f.Reason += "; " + steps
		}
	} else {
		f.Since, f.At, f.Reason, f.Runs, f.Told = time.Time{}, time.Time{}, "", 0, false
		switch {
		case steps != "":
			if f.Step == "" {
				f.StepAt = now
			}
			f.Step = steps
		case rep.Status == "updated" || strings.HasSuffix(rep.Desktop, " installed"):
			f.Step, f.StepAt, f.StepTold = "", time.Time{}, false
		}
	}
	if f.Reason == "" && f.Step == "" {
		_ = os.Remove(filepath.Join(root, updateFailedFile))
		return
	}
	stopped := !f.Told && f.Runs >= updateTellRuns && now.Sub(f.Since) >= updateTellAfter
	step := !f.StepTold && f.Step != "" && now.Sub(f.StepAt) >= updateTellAfter
	f.Told, f.StepTold = f.Told || stopped, f.StepTold || step
	if !r.writeUpdateFailure(root, f) || !stopped && !step {
		return
	}
	since := f.Since
	if step && (!stopped || f.StepAt.Before(since)) {
		since = f.StepAt
	}
	if !r.tellUpdateFailure(root, since) {
		f.Told, f.StepTold = f.Told && !stopped, f.StepTold && !step
		r.writeUpdateFailure(root, f)
	}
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

func (r *runner) tellUpdateFailure(root string, since time.Time) bool {
	entries, err := fleet.List(root)
	if err != nil {
		return false
	}
	ctx := r.ctx()
	clicks, cancel := context.WithCancel(ctx)
	cancel()
	text := "the hourly update has failed since " + since.Local().Format("2006-01-02 15:04") + "; run `hand doctor`"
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
