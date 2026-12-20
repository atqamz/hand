package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/proc"
)

type signInCheck struct {
	status []string
	login  string
}

var signInChecks = map[string]signInCheck{
	"claude": {[]string{"auth", "status"}, "claude auth login"},
	"codex":  {[]string{"login", "status"}, "codex login"},
	"gh":     {[]string{"auth", "status"}, "gh auth login"},
}

func (r *runner) signedIn(ctx context.Context, name, bin string) (string, string) {
	sc, ok := signInChecks[name]
	if !ok {
		return "unknown", name + " has no status command Hand can run; if a worker stops at a login prompt, sign in with " + name
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, sc.status...)
	cmd.Env, cmd.WaitDelay = r.env.Environ(), time.Second
	proc.NoWindow(cmd)
	var exit *exec.ExitError
	switch err := cmd.Run(); {
	case err == nil:
		return "ok", ""
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		level := "fail"
		if name == "gh" {
			level = "warn"
		}
		return level, "not signed in; run `" + sc.login + "`"
	default:
		return "unknown", "`" + bin + " " + strings.Join(sc.status, " ") + "` could not be run: " + err.Error()
	}
}

type tool struct{ name, bin string }

func (r *runner) doctorSignedIn(ctx context.Context, c *checks, tools []tool) {
	levels, fixes := make([]string, len(tools)), make([]string, len(tools))
	var wg sync.WaitGroup
	for i, t := range tools {
		wg.Go(func() { levels[i], fixes[i] = r.signedIn(ctx, t.name, t.bin) })
	}
	wg.Wait()
	for i, t := range tools {
		c.add("signed in "+t.name, levels[i], fixes[i])
	}
}

func (r *runner) headless() bool {
	return runtime.GOOS == "linux" && r.env.Getenv("DISPLAY") == "" && r.env.Getenv("WAYLAND_DISPLAY") == ""
}

func (r *runner) doctorHeadless(ctx context.Context, c *checks) {
	run, ok := luvus.UserManager(r.env.Environ())
	if !ok {
		why := "no systemd user session in this shell; log in over SSH or a console and run `hand doctor` again"
		c.add("linger", "unknown", why)
		c.add("board at boot", "unknown", why)
		return
	}
	query := func(bin string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(run), bin), args...)
		cmd.Env, cmd.WaitDelay = r.env.Environ(), time.Second
		out, err := cmd.Output()
		return string(out), err
	}
	out, err := query("loginctl", "show-user", strconv.Itoa(os.Getuid()), "--property=Linger", "--value")
	switch got := strings.TrimSpace(out); {
	case err != nil:
		c.add("linger", "unknown", "`loginctl show-user` could not be run: "+err.Error())
	case got == "yes":
		c.add("linger", "ok", "")
	default:
		c.add("linger", "fail", "the user manager stops at the last logout, so nothing starts at boot; run `loginctl enable-linger`")
	}
	out, err = query("systemctl", "--user", "show", boardUnit+".service", "-p", "LoadState", "-p", "UnitFileState", "-p", "WantedBy")
	props := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(l, "=")
		props[k] = strings.TrimSpace(v)
	}
	wants := strings.Fields(props["WantedBy"])
	switch {
	case err != nil:
		c.add("board at boot", "unknown", "`systemctl --user show` could not be run: "+err.Error())
	case props["LoadState"] != "loaded":
		c.add("board at boot", "fail", "no board unit is installed; run `hand unit board --headless > ~/.config/systemd/user/"+boardUnit+".service`, then `systemctl --user daemon-reload` and `systemctl --user enable --now "+boardUnit+"`")
	case props["UnitFileState"] != "enabled":
		c.add("board at boot", "fail", "the board unit is "+props["UnitFileState"]+"; run `systemctl --user enable --now "+boardUnit+"`")
	case slices.Contains(wants, "default.target"):
		c.add("board at boot", "ok", "")
	default:
		c.add("board at boot", "fail", "the board unit waits for a graphical session that this host never starts; run `hand unit board --headless > ~/.config/systemd/user/"+boardUnit+".service`, then `systemctl --user daemon-reload` and `systemctl --user reenable "+boardUnit+"`")
	}
}
