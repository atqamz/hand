//go:build unix

package update

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fleet"
)

func (f *fixture) mcpRuns(t *testing.T, name, exe string) string {
	t.Helper()
	run := filepath.Join(f.alpha, "mcp-run")
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(run, name+".pid")
	f.running(t, path, exe)
	return path
}

func TestMCPUpdateStopsARunningServiceWithoutAJournalOrARestart(t *testing.T) {
	f := newCycle(t)
	token := "sk-" + strings.Repeat("a", 24)
	browser := f.mcpRuns(t, "browser", f.target)
	hidden := f.mcpRuns(t, token, f.target)
	rep, err := Run(context.Background(), f.o)
	if err != nil || rep.Failed || rep.Status != "updated" {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	if got := f.processCalls(t); !slices.Equal(got, []string{"kill", "kill", "hand init @ " + f.alpha}) {
		t.Fatalf("calls = %q: a service is stopped and never started by update", got)
	}
	want := []UnitResult{{"mcp alpha browser", "stop", "ok"}, {"mcp alpha service #2", "stop", "ok"}}
	if !slices.Equal(rep.Units, want) {
		t.Fatalf("units = %+v", rep.Units)
	}
	if !slices.Contains(rep.Help, mcpLine) {
		t.Fatalf("help = %q", rep.Help)
	}
	absent(t, browser)
	absent(t, hidden)
	absent(t, filepath.Join(f.root, "update.json"))
	if strings.Contains(strings.Join(rep.Help, "\n"), token) || strings.Contains(strings.Join(unitNames(rep.Units), "\n"), token) {
		t.Fatalf("a token-shaped service name was printed: %+v", rep)
	}
}

func unitNames(units []UnitResult) []string {
	var out []string
	for _, u := range units {
		out = append(out, u.Name, u.Action, u.Result)
	}
	return out
}

func TestMCPUpdateLeavesAServiceOfAnotherBinaryRunning(t *testing.T) {
	f := newCycle(t)
	other := filepath.Join(t.TempDir(), "other-hand")
	path := f.mcpRuns(t, "browser", other)
	rep, err := Run(context.Background(), f.o)
	if err != nil || rep.Failed {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	if got := f.processCalls(t); !slices.Equal(got, []string{"hand init @ " + f.alpha}) {
		t.Fatalf("calls = %q", got)
	}
	if !slices.Equal(rep.Units, []UnitResult{{"mcp alpha browser", "stop", "skipped: runs " + other}}) || slices.Contains(rep.Help, mcpLine) {
		t.Fatalf("report = %+v", rep)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("a service of another binary lost its pid file: %v", err)
	}
}

func TestMCPUpdateCheckOnlySaysWhatItWouldStop(t *testing.T) {
	f := newCycle(t)
	f.o.Check = true
	path := f.mcpRuns(t, "browser", f.target)
	rep, err := Run(context.Background(), f.o)
	if err != nil || rep.Failed {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	if got := f.log(t, "kill"); len(got) != 0 {
		t.Fatalf("calls = %q", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("a check removed the pid file: %v", err)
	}
	if len(rep.Units) != 1 || rep.Units[0] != (UnitResult{"mcp alpha browser", "stop", "would run"}) {
		t.Fatalf("units = %+v", rep.Units)
	}
}

func TestMCPUpdateLeavesAServiceRunningWhenOnlyTheLuvusPinChanged(t *testing.T) {
	for _, check := range []bool{false, true} {
		f := newCycle(t)
		f.current()
		keepLuvusIn(t, fleet.LuvusStore(f.alpha), "0.14.3")
		f.o.Check = check
		path := f.mcpRuns(t, "browser", f.target)
		rep, err := Run(context.Background(), f.o)
		if err != nil || rep.Failed {
			t.Fatalf("check=%v: report = %+v, %v", check, rep, err)
		}
		if got := f.log(t, "kill"); len(got) != 0 {
			t.Fatalf("check=%v: calls = %q", check, got)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("check=%v: a Luvus repin removed the pid file: %v", check, err)
		}
		for _, u := range rep.Units {
			if strings.HasPrefix(u.Name, "mcp ") {
				t.Fatalf("check=%v: units = %+v", check, rep.Units)
			}
		}
		if slices.Contains(rep.Help, mcpLine) {
			t.Fatalf("check=%v: help = %q", check, rep.Help)
		}
	}
}

func TestMCPUpdateStopsAServiceInAHomeWhoseNameHoldsPatternCharacters(t *testing.T) {
	f := newCycle(t)
	_, home := newFleetAt(t, f.root, "bracket", filepath.Join(t.TempDir(), "a[b]*?"))
	if err := os.MkdirAll(filepath.Join(home, "mcp-run"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "mcp-run", "browser.pid")
	f.running(t, path, f.target)
	rep, err := Run(context.Background(), f.o)
	if err != nil || rep.Failed {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	if !slices.Contains(unitNames(rep.Units), "mcp bracket browser") {
		t.Fatalf("units = %+v", rep.Units)
	}
	absent(t, path)
}
