package cli

import (
	"errors"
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
	for name, c := range map[string]struct {
		runs  []run
		says  []string
		count int
		since int
	}{
		"a step failed, then a run with nothing to do":  {runs: []run{step, ok}, says: []string{"the board did not start"}},
		"a step failed, then a repaired journal":        {runs: []run{step, ran(update.Report{Status: "repaired"})}, says: []string{"the board did not start"}},
		"a step failed, then a new build":               {runs: []run{step, ran(update.Report{Status: "updated"})}},
		"a step failed, then a new window":              {runs: []run{step, ran(update.Report{Status: "up to date", Desktop: "1.0.0 installed"})}},
		"a step failed, then a run by hand":             {runs: []run{step, {manual: true, rep: ok.rep}}},
		"a step failed, then offline, then online":      {runs: []run{step, ok, offline, ok}, says: []string{"the board did not start"}},
		"a step failed, days that work, then offline":   {runs: slices.Concat([]run{step}, slices.Repeat([]run{ok}, 72), []run{offline, offline}), says: []string{"no network", "the board did not start"}, count: 2, since: 73},
		"the error that stopped comes before the steps": {runs: []run{{rep: update.Report{Failed: true, Failures: []string{"the pin of beta is unusable"}}, err: errors.New("back up fleet alpha: disk full")}}, says: []string{"back up fleet alpha", "the pin of beta"}, count: 1},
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
			for _, want := range c.says {
				if strings.Count(said, want) != 1 || strings.Index(said, want) < at {
					t.Fatalf("says = %q, want %q once each and in this order", said, c.says)
				}
				at = strings.Index(said, want)
			}
		})
	}
}
