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

type updateFailure struct {
	Since   time.Time `json:"since"`
	At      time.Time `json:"at"`
	Reason  string    `json:"reason"`
	Runs    int       `json:"runs"`
	Told    bool      `json:"told,omitempty"`
	Partial bool      `json:"partial,omitempty"`
}

func (f updateFailure) String() string {
	return "failed at " + f.At.Format(time.RFC3339) + ": " + f.Reason
}

func readUpdateFailure(root string) (updateFailure, bool) {
	var f updateFailure
	b, err := os.ReadFile(filepath.Join(root, updateFailedFile))
	return f, err == nil && json.Unmarshal(b, &f) == nil
}

func (r *runner) noteUpdate(root string, auto bool, rep update.Report, err error) {
	f, failed := readUpdateFailure(root)
	path := filepath.Join(root, updateFailedFile)
	var why string
	switch {
	case errors.Is(err, update.ErrRunning):
		return
	case rep.Failed:
		why = strings.Join(rep.Failures, "; ")
	case err != nil:
		why = err.Error()
	default:
		moved := rep.Status != "up to date" || strings.HasSuffix(rep.Desktop, " installed")
		if !auto || !f.Partial || moved {
			_ = os.Remove(path)
		}
		return
	}
	if !auto {
		return
	}
	now := r.env.Now().UTC()
	if !failed {
		f = updateFailure{Since: now}
	}
	f.At, f.Reason, f.Partial = now, strings.Join(strings.Fields(why), " "), rep.Failed
	f.Runs++
	tell := !f.Told && f.Runs >= updateTellRuns && now.Sub(f.Since) >= updateTellAfter
	f.Told = f.Told || tell
	b, err := json.Marshal(f)
	if err == nil {
		err = writeFile(path, string(b))
	}
	if err != nil {
		_, _ = fmt.Fprintf(r.env.Stderr, "update: cannot record the failure: %v\n", err)
	} else if tell {
		r.tellUpdateFailure(root, f.Since)
	}
}

func (r *runner) tellUpdateFailure(root string, since time.Time) {
	entries, err := fleet.List(root)
	if err != nil {
		return
	}
	ctx := r.ctx()
	clicks, cancel := context.WithCancel(ctx)
	cancel()
	text := "the hourly update fails since " + since.Local().Format("2006-01-02 15:04") + "; run `hand doctor`"
	sent := map[string]bool{}
	for _, e := range entries {
		if e.State != "ok" {
			continue
		}
		st, err := state.Open(filepath.Join(e.Home, "hand.db"), r.env.Now)
		if err != nil {
			continue
		}
		w := &watcher{r: updateRunner(r, root, e), st: st, clickCtx: clicks}
		if err := st.RecordAlert(ctx, "update.failed", "update", text, ""); err != nil {
			_, _ = fmt.Fprintf(r.env.Stderr, "alert feed: %v\n", err)
		}
		p, _ := harness.LoadPolicy(e.Home)
		if command := strings.Join(p.Notify, "\x00"); !sent[command] {
			sent[command] = true
			w.send(ctx, "update.failed", "update", text)
			w.pending.Wait()
		}
		_ = st.Close()
	}
}

func (r *runner) doctorUpdate(c *checks, root string) {
	if f, failed := readUpdateFailure(root); failed {
		c.add("update", "warn", "the hourly update "+f.String()+"; run `hand update`")
	}
}
