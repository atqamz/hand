package cli

import (
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"unicode"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/state"
)

func init() {
	commands["unit"] = cmdUnit
}

var unitOS = runtime.GOOS

const unitStopSec = "20"

func cmdUnit(r *runner, args []string) error {
	if unitOS != "linux" {
		return usageError{"unit: units are systemd-only and this OS has none; see Autostart in the README"}
	}
	set := flags("unit")
	addr := set.String("addr", "127.0.0.1:7777", "listen address baked into the board unit")
	headless := set.Bool("headless", false, "start with the user manager (default.target) for a host with no graphical session")
	iroh := set.Bool("iroh", false, "add --iroh to the board's command so a Companion can reach it over iroh")
	pos, err := parse(set, args, 1)
	if err != nil {
		return err
	}
	switch {
	case pos[0] == "watch":
		return usageError{"unit watch was removed: the board keeps watchers alive; run `hand unit board` and see Autostart in the README to migrate"}
	case pos[0] != "board":
		return usageError{"unit: want board, got " + pos[0]}
	case strings.ContainsFunc(*addr, unicode.IsSpace):
		return usageError{"unit: --addr must not contain spaces"}
	case *iroh && !loopbackAddr(*addr):
		return usageError{"unit: --iroh needs --addr on a loopback address"}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	root := ""
	if r.env.Getenv("SECONDHAND_HOME") != "" {
		if root, err = fleet.Root(r.env.Getenv); err != nil {
			return err
		}
	}
	path := r.env.Getenv("PATH")
	if _, err := unitValue(path); err != nil {
		return fmt.Errorf("%w: PATH holds a quote, backslash or control character, which a systemd unit cannot hold; fix PATH, then run `hand unit` again", state.ErrInvalid)
	}
	vals := []string{exe, root, path}
	for i, v := range vals {
		if vals[i], err = unitValue(v); err != nil {
			return err
		}
	}
	exe, root, path = vals[0], vals[1], vals[2]
	service := ""
	if root != "" {
		service += `Environment="SECONDHAND_HOME=` + root + "\"\n"
	}
	if path != "" {
		service += `Environment="PATH=` + path + "\"\n"
	}
	after, target, boardArgs := "After=graphical-session.target\n", "graphical-session.target", ""
	if *headless {
		after, target = "", "default.target"
	}
	if *iroh {
		boardArgs = " --iroh"
	}
	_, err = io.WriteString(r.env.Stdout, "[Unit]\n"+
		"Description=Hand board\n"+
		after+"\n"+
		"[Service]\n"+
		service+
		`ExecStart="`+exe+`" board --addr `+*addr+boardArgs+"\n"+
		"Restart=on-failure\n"+
		"RestartSec=5\n"+
		"RestartPreventExitStatus=3\n"+
		"TimeoutStopSec="+unitStopSec+"\n\n"+
		"[Install]\n"+
		"WantedBy="+target+"\n")
	return err
}

func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	ip := net.ParseIP(host)
	return err == nil && ip != nil && ip.IsLoopback()
}

func unitValue(s string) (string, error) {
	if strings.ContainsFunc(s, func(c rune) bool { return c < ' ' || c == 0x7f || strings.ContainsRune(`"'\`, c) }) {
		return "", fmt.Errorf("%w: %q cannot go into a systemd unit; rename it without quotes, backslashes or control characters", state.ErrInvalid, s)
	}
	return strings.ReplaceAll(s, "%", "%%"), nil
}
