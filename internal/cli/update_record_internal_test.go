package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/update"
)

func TestWhichUpdateRunsKeepTheLastFailure(t *testing.T) {
	t.Parallel()
	type run struct {
		manual bool
		rep    update.Report
		err    error
	}
	ran := func(rep update.Report) run { return run{rep: rep} }
	ok := ran(update.Report{Status: "up to date"})
	step := run{rep: update.Report{Status: "updated", Failed: true, Failures: []string{"the board did not start"}}, err: errSteps}
	offline := run{err: errors.New("no network")}
	fails := func(status string, steps ...string) run {
		return run{rep: update.Report{Status: status, Failed: true, Failures: steps}, err: errSteps}
	}
	named := func(name, text string) run {
		r := fails("up to date", text)
		r.rep.Steps = []string{name}
		return r
	}
	x, y := "the Luvus switch of x failed", "the Luvus switch of y failed"
	open := func(hour int, step string) string {
		return fmt.Sprintf("failed step since 2026-12-01T%02d:00:00Z: %s", hour, step)
	}
	for name, c := range map[string]struct {
		runs  []run
		says  []string
		count int
		since int
		steps int
	}{
		"a step failed, then a run with nothing to do":  {runs: []run{step, ok}, says: []string{"the board did not start"}, steps: 1},
		"a step failed, then a repaired journal":        {runs: []run{step, ran(update.Report{Status: "repaired"})}, says: []string{"the board did not start"}, steps: 1},
		"a step failed, then a new build":               {runs: []run{step, ran(update.Report{Status: "updated"})}},
		"a step failed, then a new window":              {runs: []run{step, ran(update.Report{Status: "up to date", Desktop: "1.0.0 installed"})}},
		"a step failed, then a run by hand":             {runs: []run{step, {manual: true, rep: ok.rep}}},
		"a step failed, then offline, then online":      {runs: []run{step, ok, offline, ok}, says: []string{"the board did not start"}, steps: 1},
		"a step failed, days that work, then offline":   {runs: slices.Concat([]run{step}, slices.Repeat([]run{ok}, 72), []run{offline, offline}), says: []string{"no network", "the board did not start"}, count: 2, since: 73, steps: 1},
		"the error that stopped comes before the steps": {runs: []run{{rep: update.Report{Failed: true, Failures: []string{"the pin of beta is unusable"}}, err: errors.New("back up fleet alpha: disk full")}}, says: []string{"back up fleet alpha", "the pin of beta"}, count: 1, steps: 1},
		"a second step failed later":                    {runs: []run{fails("up to date", x), ok, fails("up to date", y)}, says: []string{open(0, x), open(2, y)}, steps: 2},
		"a second step failed after the first was told": {runs: slices.Concat([]run{fails("up to date", x)}, slices.Repeat([]run{ok}, 7), []run{fails("up to date", y)}), says: []string{open(0, x), open(8, y)}, steps: 2},
		"a new build installs and another step fails":   {runs: []run{fails("up to date", x), ok, ok, fails("updated", y)}, says: []string{open(3, y)}, steps: 1},
		"a step is open, a stopped run fails another":   {runs: []run{fails("up to date", x), ok, {rep: fails("", y).rep, err: offline.err}, ok}, says: []string{open(0, x), open(2, y)}, steps: 2},
		"a step fails again with another error":         {runs: []run{fails("up to date", x+" (timeout)"), fails("up to date", x+" (refused)")}, says: []string{open(0, x+" (refused)")}, steps: 1},
		"steps named apart, texts alike up to a (":      {runs: []run{named("init /a (1)", "init in /a (1) failed"), named("init /a (2)", "init in /a (2) failed")}, says: []string{open(0, "init in /a (1) failed"), open(1, "init in /a (2) failed")}, steps: 2},
		"a run that pinned nothing installs nothing":    {runs: []run{fails("up to date", x), {rep: update.Report{Status: "updated", NothingNew: true}}}, says: []string{open(0, x)}, steps: 1},
		"the run stopped, then a run with no new one":   {runs: []run{offline, ok}},
		"another update runs":                           {runs: []run{offline, {err: update.ErrRunning}}, says: []string{"no network"}, count: 1},
		"a run by hand fails":                           {runs: []run{offline, {manual: true, err: errors.New("disk full")}}, says: []string{"no network"}, count: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, start := t.TempDir(), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			now := start
			r := &runner{env: Env{Now: func() time.Time { return now }}}
			for i, x := range c.runs {
				now = start.Add(time.Duration(i) * time.Hour)
				r.noteUpdate(root, !x.manual, x.rep, x.err)
			}
			f, kept := readUpdateFailure(root)
			if kept != (len(c.says) > 0) || f.Runs != c.count || c.count > 0 && !f.Since.Equal(start.Add(time.Duration(c.since)*time.Hour)) {
				t.Fatalf("record = %+v, %v", f, kept)
			}
			said, at := f.String(), -1
			if got := strings.Count(said, "failed step since "); got != c.steps {
				t.Fatalf("says = %q, want %d steps", said, c.steps)
			}
			for _, want := range c.says {
				if strings.Count(said, want) != 1 || strings.Index(said, want) < at {
					t.Fatalf("says = %q, want %q once each and in this order", said, c.says)
				}
				at = strings.Index(said, want)
			}
		})
	}
}
