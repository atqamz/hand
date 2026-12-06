package harness

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/state"
)

const (
	MCPFailRestarts = 5
	MCPFailWindow   = 10 * time.Minute
	MCPRestartKeep  = time.Hour
	MCPStartWait    = 30 * time.Second
)

type MCPServiceInfo struct {
	Name     string
	Shown    string
	State    string
	Port     int
	Since    time.Time
	Restarts int
	Failing  bool
	Attempts int
}

func MCPRunFile(home, name, ext string) string {
	return filepath.Join(home, "mcp-run", name+"."+ext)
}

func MCPRunNames(home, ext string) []string {
	entries, _ := os.ReadDir(filepath.Join(home, "mcp-run"))
	var out []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), "."+ext); ok && !e.IsDir() {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func MCPServedPath(p string) bool {
	u, err := url.Parse("http://" + MCPServiceHost + ":1" + p)
	return err == nil && strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && u.Host == MCPServiceHost+":1" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.EscapedPath() == p && !strings.ContainsAny(p, "@\\ ")
}

func MCPReadPort(home, name string) int {
	b, err := os.ReadFile(MCPRunFile(home, name, "port"))
	if err != nil {
		return 0
	}
	port, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return port
}

func MCPUsers(ctx context.Context, st *state.Store, port int) (int, error) {
	live, err := st.LiveAttempts(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range live {
		m := ArgvMCP(a.Argv)
		path := m.File
		if path != "" && filepath.Base(filepath.Dir(path)) == "gen" && filepath.Base(filepath.Dir(filepath.Dir(path))) == "mcp-run" {
			if b, err := os.ReadFile(path); err == nil && MCPUsesPort(b, port) {
				n++
				continue
			}
		}
		if slices.ContainsFunc(m.URLs, func(u string) bool { return MCPURLUsesPort(u, port) }) {
			n++
		}
	}
	return n, nil
}

func MCPRestarts(home, name string, now time.Time) []time.Time {
	b, err := os.ReadFile(MCPRunFile(home, name, "restarts"))
	if err != nil {
		return nil
	}
	var out []time.Time
	for _, line := range strings.Fields(string(b)) {
		if t, err := time.Parse(time.RFC3339, line); err == nil && now.Sub(t) < MCPRestartKeep {
			out = append(out, t)
		}
	}
	return out
}

func MCPNoteRestart(home, name string, now time.Time) []time.Time {
	times := append(MCPRestarts(home, name, now), now)
	lines := make([]string, len(times))
	for i, t := range times {
		lines[i] = t.UTC().Format(time.RFC3339)
	}
	_ = os.WriteFile(MCPRunFile(home, name, "restarts"), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	return times
}

func MCPFlapping(times []time.Time, now time.Time) bool {
	return len(slices.DeleteFunc(slices.Clone(times), func(t time.Time) bool { return now.Sub(t) >= MCPFailWindow })) >= MCPFailRestarts
}

func ReadMCPServices(ctx context.Context, st *state.Store, home string, now time.Time) ([]MCPServiceInfo, error) {
	names := MCPRunNames(home, "lock")
	out := make([]MCPServiceInfo, 0, len(names))
	for i, name := range names {
		if !state.ValidProjectName(name) {
			continue
		}
		shown := MCPName(name, fmt.Sprintf("service #%d", i+1))
		held, err := flock.Held(MCPRunFile(home, name, "lock"))
		if err != nil {
			var pe *fs.PathError
			if errors.As(err, &pe) {
				err = pe.Err
			}
			return nil, fmt.Errorf("the lock of shared MCP server %s: %w", shown, err)
		}
		s := MCPServiceInfo{Name: name, Shown: shown, Port: MCPReadPort(home, name)}
		times := MCPRestarts(home, name, now)
		s.Restarts, s.Failing = len(times), MCPFlapping(times, now)
		if s.Port > 0 {
			if s.Attempts, err = MCPUsers(ctx, st, s.Port); err != nil {
				return nil, err
			}
		}
		if info, err := os.Stat(MCPRunFile(home, name, "pid")); held && err == nil {
			s.Since = info.ModTime()
		}
		answered := held && !s.Failing && mcpDial(s.Port)
		switch {
		case !held && s.Attempts > 0:
			s.State = "down"
		case !held:
			s.State = "stopped"
		case s.Failing:
			s.State = "failed"
		case answered && s.Attempts > 0:
			s.State = "up"
		case answered:
			s.State = "idle"
		case now.Sub(s.Since) < MCPStartWait:
			s.State = "starting"
		default:
			s.State = "down"
		}
		out = append(out, s)
	}
	return out, nil
}

func mcpDial(port int) bool {
	if port <= 0 {
		return false
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(MCPServiceHost, strconv.Itoa(port)), 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}
