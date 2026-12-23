package uninstall

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/toon"
)

func (o Options) servers() (blocked, left []string) {
	marks, err := fleet.Bookmarks(o.Root)
	if err != nil {
		return nil, nil
	}
	getenv := func(name string) string {
		if name == "HAND_LUVUS_SOCKET" {
			return ""
		}
		return o.Getenv(name)
	}
	ctx := context.Background()
	for _, f := range marks {
		session := fleet.Session(f.ID)
		bin, binErr := o.luvusBin(f.Home)
		socket, dir := luvus.SocketPath(getenv, session), luvus.SessionDir(getenv, session)
		if o.OS == "windows" {
			if bin == "" && binErr == nil {
				continue
			}
			err := binErr
			if bin != "" {
				socket, dir, err = luvus.Address(ctx, bin, session, o.Environ)
			}
			if errors.Is(err, luvus.ErrNoSession) {
				continue
			}
			if err != nil {
				left = append(left, fmt.Sprintf("the Luvus server of the fleet in %s was not checked (%v)", f.Home, err))
				continue
			}
		}
		if !(luvus.Client{Socket: socket}).Running(ctx) {
			continue
		}
		if bin == "" {
			left = append(left, fmt.Sprintf("the Luvus server of the fleet in %s still runs and no luvus binary was found to stop it: end %s", f.Home, serverProcess(dir)))
			continue
		}
		blocked = append(blocked, fmt.Sprintf("the Luvus server of the fleet in %s is running, and stopping it ends every agent in it; stop it with `%s`", f.Home, stopCommand(o.OS, bin, session)))
	}
	return blocked, left
}

func (o Options) luvusBin(home string) (string, error) {
	pin, ok, err := fleet.LoadPin(o.Root, home)
	if ok && err == nil {
		if err = pin.Verify(); err == nil {
			return pin.Path, nil
		}
	}
	if bin, lookErr := harness.LookPath("luvus", o.Getenv("PATH")); lookErr == nil {
		return bin, nil
	}
	return "", err
}

func serverProcess(dir string) string {
	file := filepath.Join(dir, "server.pid")
	var pid int
	b, _ := os.ReadFile(file)
	if _, err := fmt.Sscan(string(b), &pid); err != nil || pid <= 0 {
		return "the process that " + file + " names"
	}
	return fmt.Sprintf("process %d", pid)
}

func stopCommand(goos, bin, session string) string {
	quoted := toon.ShellQuote(bin)
	if goos == "windows" {
		quoted = "& '" + strings.ReplaceAll(bin, "'", "''") + "'"
	}
	return quoted + " --session " + session + " server stop"
}
