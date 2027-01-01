package desktop_test

import (
	"slices"
	"testing"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	longHost   = "studio-workstation-in-the-back-room.example"
	longRunner = "attic-server-with-a-very-long-name-01234"
	longTitle  = "Check every link in the docs, the site and the release notes, then list the broken ones"
)

func machinesDay(t *testing.T, host, runner, third string, machines []desktop.Machine, need string) *fixture {
	t.Helper()
	f := clearDay(t)
	row := func(ref, title, attempt, harness, model, created, machine string) desktop.TaskRow {
		return desktop.TaskRow{Ref: ref, Title: title, Project: "web", Status: "active", State: "running", Attempt: &desktop.Attempt{
			Ref: attempt, Task: ref, Harness: harness, Model: model, Status: "running", CreatedAt: created, Machine: machine}}
	}
	ts := f.tasks[fleetID]
	done := ts.Groups[len(ts.Groups)-1]
	done.Tasks = done.Tasks[:4]
	ts.Groups = []desktop.TaskGroup{{Name: "Active", Count: 3, Tasks: []desktop.TaskRow{
		row("t21", "Draw the new price page", "a31", "claude", "sonnet", "2026-11-09T11:18:00Z", host),
		row("t22", "Speed up the search tests", "a32", "codex", "gpt-5", "2026-11-09T10:40:00Z", runner),
		row("t23", third, "a33", "claude", "sonnet", "2026-11-09T11:26:00Z", runner),
	}}, done}
	f.tasks[fleetID] = ts
	f.fleets[0].Name, f.fleets[1].Name = "kiln", "garden"
	setStatus(f, func(st *desktop.Status) {
		st.FleetName, st.Machines = "kiln", machines
		if need != "" {
			st.Needs = desktop.Needs{Waiting: 1, WorstCount: 1, Worst: "unreachable", WorstWord: "UNREACHABLE", Items: []desktop.Need{{
				Kind: "unreachable", Ref: runner, Title: need, Word: "UNREACHABLE", Tone: "fail", Task: "t22", Attempt: "a32"}}}
		}
	})
	return f
}

func machinePair(host, runner string) []desktop.Machine {
	return []desktop.Machine{{Name: host, State: "connected", Working: 1}, {Name: runner, State: "connected", Working: 2}}
}

func TestScenesMachines(t *testing.T) {
	inUTC(t)
	const third = "Check every link in the docs"
	silent := []desktop.Machine{{Name: "studio", State: "connected", Working: 1},
		{Name: "attic", State: "unreachable", Working: 2, LastSeen: "2026-11-09T11:02:00Z", OpenOrders: 1}}
	for _, sc := range []struct {
		shot          string
		width, height int
		dark          bool
		host, runner  string
		third, need   string
		machines      []desktop.Machine
		labels, texts []string
	}{
		{shot: "229-machines-two-1440x900-dark", width: 1440, height: 900, dark: true, host: "studio", runner: "attic", third: third,
			machines: machinePair("studio", "attic"),
			labels: []string{"Machines", "Working a31 on t21: Draw the new price page, machine studio",
				"Working a32 on t22: Speed up the search tests, machine attic"},
			texts: []string{"studio", "attic", "1 working", "2 working"}},
		{shot: "230-machines-unreachable-1084x712-light", width: 1084, height: 712, host: "studio", runner: "attic", third: third,
			need: "Runner attic unreachable since 11:02; a32, a33 are not ended; 1 order held", machines: silent,
			labels: []string{"Working a31 on t21: Draw the new price page, machine studio",
				"Unreachable a32 on t22: Speed up the search tests, machine attic",
				"Unreachable a33 on t23: " + third + ", machine attic"},
			texts: []string{"1 working", "unreachable since 11:02 · 1 order held"}},
		{shot: "231-machines-long-names-1084x712-dark", width: 1084, height: 712, dark: true, host: longHost, runner: longRunner, third: longTitle,
			machines: machinePair(longHost, longRunner),
			labels:   []string{"Working a33 on t23: " + longTitle + ", machine " + longRunner},
			texts:    []string{longHost, longRunner, "1 working", "2 working"}},
		{shot: "232-machines-long-names-760x700-light", width: 760, height: 700, host: longHost, runner: longRunner, third: longTitle,
			machines: machinePair(longHost, longRunner),
			labels:   []string{"Machines", "Working a33 on t23: " + longTitle + ", machine " + longRunner},
			texts:    []string{longHost, longRunner, "2 working"}},
		{shot: "233-machines-one-1440x900-dark", width: 1440, height: 900, dark: true, third: third,
			labels: []string{"Working a31 on t21: Draw the new price page", "Working a32 on t22: Speed up the search tests"}},
		{shot: "234-machines-update-1084x712-light", width: 1084, height: 712, host: "studio", runner: "attic", third: third,
			machines: []desktop.Machine{{Name: "studio", State: "connected", Working: 1},
				{Name: "attic", State: "connected", Working: 2, OpenOrders: 1, NeedsUpdate: true}, {Name: "loft", State: "paired"}},
			labels: []string{"Machines", "Working a32 on t22: Speed up the search tests, machine attic"},
			texts:  []string{"1 working", "needs update · 1 order held", "loft", "paired"}},
	} {
		t.Run(sc.shot, func(t *testing.T) {
			h := clearWindow(t, sc.width, sc.height, sc.dark, machinesDay(t, sc.host, sc.runner, sc.third, sc.machines, sc.need))
			narrow := sc.width < kit.BoardWidth
			if narrow {
				h.click("Working")
				h.wait()
			}
			bothThemes(h.tt, func() {
				for _, label := range sc.labels {
					r, ok := h.tt.Find(label)
					if !ok {
						t.Errorf("no element is labelled %q in %q", label, h.tt.Texts())
						continue
					}
					if r.X < 0 || r.X+r.W > float32(sc.width)+pxRound {
						t.Errorf("%q spans %.0f to %.0f in a %d wide window", label, r.X, r.X+r.W, sc.width)
					}
				}
				mustText(t, h.tt, sc.texts...)
				if sc.machines == nil && slices.Contains(h.tt.Texts(), "Machines") {
					t.Errorf("one machine draws a machine list: %q", h.tt.Texts())
				}
				for _, above := range []string{"Workers", "Delivered today"} {
					if list, ok := h.tt.Find(above); ok && sc.machines != nil {
						if under, ok := h.tt.Find("Machines"); !ok || under.Y < list.Y+list.H-pxRound {
							t.Errorf("the machine list is at %.0f, not under %q that ends at %.0f", under.Y, above, list.Y+list.H)
						}
					}
				}
				for _, name := range []string{sc.host, sc.runner} {
					if r, ok := h.tt.Find(name); ok && r.W > 121 {
						t.Errorf("the name %q is %.0f wide and takes the row", name, r.W)
					}
				}
				if sc.machines != nil {
					named := 0
					for _, text := range h.tt.Texts() {
						if text == sc.runner {
							named++
						}
					}
					want := 3
					if sc.need != "" {
						want++
					}
					if named != want {
						t.Errorf("%q is written %d times, want %d: the list, its two rows and any need", sc.runner, named, want)
					}
				}
				if line, ok := h.tt.Find("2 working"); ok {
					if list, _ := h.tt.Find("Machines"); line.X-list.X > kit.ListEdge+121+kit.Space8 {
						t.Errorf("the line starts %.0f into the machine list, so the name is not cut", line.X-list.X)
					}
				}
			})
			h.tt.SetDark(sc.dark)
			h.tt.Frame()
			shotSized(t, h.tt, sc.shot, sc.width, sc.height)
		})
	}
}
