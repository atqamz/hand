package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/gitcfg"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
)

func (r *runner) doctorRunners(ctx context.Context, st *state.Store, c *checks) {
	runners, err := st.Runners(ctx)
	if err != nil {
		c.add("runners", "warn", err.Error())
		return
	}
	for _, rn := range runners {
		check := "runner " + rn.Name
		switch {
		case rn.OtherBuild(buildID()):
			detail := "needs update: it runs " + printable(rn.Version) + " and this host " + buildID() + "; run `hand update` on the older of the two"
			if rn.State == state.RunnerUnreachable {
				detail += "; not heard since " + r.since(rn.LastSeen)
			}
			c.add(check, "warn", detail)
		case rn.State == state.RunnerPaired:
			c.add(check, "info", "paired and never connected; run `hand runner run` on it")
		case rn.State == state.RunnerUnreachable:
			c.add(check, "warn", "unreachable since "+r.since(rn.LastSeen)+"; run `hand runner run` on it, or `hand runner remove "+rn.Name+"` if it is not coming back")
		default:
			c.add(check, "ok", "")
		}
	}
}

func (r *runner) doctorJoined(ctx context.Context, c *checks) {
	joined, err := r.joinedFleets("")
	if errors.Is(err, state.ErrNotFound) {
		return
	}
	if err != nil {
		c.add("joined fleets", "warn", err.Error())
		return
	}
	for _, j := range joined {
		check := "runner of fleet " + j.grant.Fleet
		serving, err := flock.Held(filepath.Join(j.dir, "run.lock"))
		var link runnerpkg.LinkState
		if err == nil {
			link, err = runnerLink(j.dir, serving)
		}
		switch {
		case err != nil:
			c.add(check, "warn", err.Error())
		case link.Link == runnerpkg.LinkConnected:
			c.add(check, "ok", "")
		case link.Link == runnerpkg.LinkRemoved:
			c.add(check, "warn", "the host removed this runner; `hand runner status` shows what is left here, and `hand runner join LINK` pairs again")
		case link.Link == runnerpkg.LinkNeedsUpdate:
			c.add(check, "warn", printable(link.Detail))
		case link.Link == runnerpkg.LinkWaiting:
			c.add(check, "warn", "waiting for the host; the output of `hand runner run` says why")
		default:
			c.add(check, "warn", "`hand runner run` is not running, so the host reaches nothing here")
		}
		r.doctorCheckouts(ctx, c, check, filepath.Join(j.dir, "home", "hand.db"))
	}
}

func (r *runner) doctorCheckouts(ctx context.Context, c *checks, check, db string) {
	var projects []state.Project
	_, err := os.Stat(db)
	if err == nil {
		err = r.pinRefusal(filepath.Dir(db))
	}
	if err == nil {
		var st *state.Store
		if st, err = state.Open(db, r.env.Now); err == nil {
			defer st.Close()
			projects, err = st.Projects(ctx)
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		c.add(check+" checkouts", "warn", err.Error())
		return
	}
	if len(projects) == 0 {
		c.add(check+" checkouts", "info", "none, so the host can start nothing here; run `hand runner project add NAME PATH`")
		return
	}
	for _, p := range projects {
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		g, err := gitcfg.Open(probe, p.Name, p.Repo, p.Settings)
		if err == nil {
			err = g.Check(probe)
		}
		cancel()
		if err != nil {
			c.add(check+" checkout "+p.Name, "warn", "it is gone or its git configuration changed; run `hand runner project add "+p.Name+" PATH` again")
			continue
		}
		c.add(check+" checkout "+p.Name, "ok", "")
	}
}
