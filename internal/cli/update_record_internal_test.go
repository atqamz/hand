package cli

import (
	"errors"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/update"
)

func TestWhichUpdateRunsKeepTheLastFailure(t *testing.T) {
	t.Parallel()
	current := update.Report{Status: "up to date"}
	for name, c := range map[string]struct {
		partial, auto bool
		rep           update.Report
		err           error
		kept          bool
	}{
		"a step failed, then a run with nothing to do": {partial: true, auto: true, rep: current, kept: true},
		"a step failed, then a new build":              {partial: true, auto: true, rep: update.Report{Status: "updated"}},
		"a step failed, then a new window":             {partial: true, auto: true, rep: update.Report{Status: "up to date", Desktop: "1.0.0 installed"}},
		"a step failed, then a run by hand":            {partial: true, rep: current},
		"the run stopped, then a run with no new one":  {auto: true, rep: current},
		"another update runs":                          {auto: true, err: update.ErrRunning, kept: true},
		"a run by hand fails":                          {err: errors.New("no network"), kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			r := &runner{env: Env{Now: func() time.Time { return time.Unix(0, 0) }}}
			first, err := update.Report{}, errors.New("disk full")
			if c.partial {
				first, err = update.Report{Failed: true, Failures: []string{"the board did not start"}}, nil
			}
			r.noteUpdate(root, true, first, err)
			r.noteUpdate(root, c.auto, c.rep, c.err)
			f, kept := readUpdateFailure(root)
			if kept != c.kept || kept && (f.Runs != 1 || f.Reason == "no network") {
				t.Fatalf("record = %+v, %v", f, kept)
			}
		})
	}
}
