package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

const attachUsage = "usage: hand attach [supervisor | aN]"

func init() {
	commands["attach"] = cmdAttach
}

func cmdAttach(r *runner, args []string) error {
	fs := flags("attach")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return usageError{attachUsage}
	}
	target := ""
	if len(pos) == 1 {
		target = pos[0]
	}
	var attemptID int64
	switch {
	case target == "", target == "supervisor":
	case strings.HasPrefix(target, "a"):
		id, err := parseID("a", target)
		if err != nil {
			return err
		}
		attemptID = id
	default:
		return usageError{"attach opens the supervisor or an attempt; " + attachUsage}
	}
	if !r.terminal() {
		return usageError{"attach needs a terminal; run it from an interactive shell"}
	}
	bin, err := r.luvusBin()
	if err != nil {
		return err
	}
	var argv []string
	err = r.withSupervisor(func(ctx context.Context, st *state.Store, c luvus.Client, _ luvus.Capabilities) error {
		session := fleet.Session(r.fleet.ID)
		pane := ""
		switch target {
		case "":
		case "supervisor":
			sup, err := runningSupervisor(ctx, st)
			if err != nil {
				return err
			}
			pane = sup.PaneID
		default:
			a, err := runningAttempt(ctx, st, attemptID)
			if err != nil {
				return fmt.Errorf("%w; see `hand attempt show %s`", err, state.AttemptRef(attemptID))
			}
			pane = a.PaneID
		}
		if target != "" && pane == "" {
			return fmt.Errorf("%w: %s has no pane recorded, so there is nothing to attach to; check it with `hand supervisor show` or `hand attempt show`", state.ErrConflict, target)
		}
		client, err := r.serverLuvus(ctx, c, bin)
		if err != nil {
			return err
		}
		argv = luvus.AttachArgv(client, session, pane)
		return nil
	})
	if err != nil {
		return err
	}
	if r.env.Exec != nil {
		return r.env.Exec(argv[0], argv, r.env.Environ())
	}
	return replaceProcess(argv, r.env.Environ())
}

func (r *runner) serverLuvus(ctx context.Context, c luvus.Client, bin string) (string, error) {
	root, err := r.rootDir()
	if err != nil {
		return "", err
	}
	pin, ok, err := fleet.LoadPin(root, r.home)
	if err != nil || !ok {
		return bin, err
	}
	server, err := c.Version(ctx)
	if err != nil {
		return "", runtimeErr(err)
	}
	if server == "" || server == pin.Version {
		return bin, nil
	}
	if kept, ok := luvus.Kept(fleet.LuvusStore(r.home), pin, server); ok {
		return kept, nil
	}
	return "", fmt.Errorf("%w: the fleet still runs on Luvus %s, not yet on the pinned %s: its workers go on, and attach works again after the switch; do not restart the Luvus server by hand", state.ErrConflict, server, pin.Version)
}

func (r *runner) terminal() bool {
	if r.env.Terminal != nil {
		return r.env.Terminal()
	}
	return stdinTerminal()
}
