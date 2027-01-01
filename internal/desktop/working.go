package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

func (a *App) workers() []TaskRow {
	var out []TaskRow
	seen := map[string]bool{}
	for _, g := range a.Tasks.Groups {
		for _, r := range g.Tasks {
			if r.Attempt == nil || r.Attempt.Status != "running" && r.Attempt.Status != "launching" || seen[r.Ref] {
				continue
			}
			seen[r.Ref] = true
			out = append(out, r)
		}
	}
	return out
}

func workerWord(r TaskRow) (state, word string) {
	switch r.Agent {
	case "blocked":
		return "blocked", "Blocked"
	case "quiet":
		return "wait", "Quiet"
	case "limited":
		return "limited", "Limited"
	}
	if r.Attempt.Status == "launching" {
		return "working", "Starting"
	}
	return "working", "Working"
}

func (a *App) workingList(c *ui.Context, k kit.Colors, p palette) {
	rows := a.workers()
	msg := a.tasksReadErr()
	ui.Column(c).Shrink(0).Gap(kit.Space2).Label("Workers").Children(func() {
		title := "Working"
		if len(rows) > 0 {
			title = fmt.Sprintf("Working %d", len(rows))
		}
		kit.ListHead(c, k, title, nil)
		if msg != "" {
			ui.Column(c).Padding(0, kit.Space8).Children(func() { a.errorCardFor(c, p, msg) })
		}
		if len(rows) == 0 {
			if msg == "" && !a.statusBehind && a.statusRead {
				quiet := "No worker is running."
				if !a.tasksRead {
					quiet = "Reading the tasks"
				}
				ui.Text(c, quiet).FontSize(kit.Meta.Size).TextColor(k.Muted).Padding(0, kit.ListEdge)
			}
			return
		}
		ui.Column(c).AlignItems(ui.Stretch).Padding(0, kit.Space8).Children(func() {
			for i, r := range rows {
				a.workerRow(c, k, r, i < len(rows)-1)
			}
		})
	})
}

const machineNameMax = 120

func (a *App) machineList(c *ui.Context, k kit.Colors) {
	if len(a.Status.Machines) == 0 {
		return
	}
	ui.Column(c).Shrink(0).Gap(kit.Space4).Label("Machines").Children(func() {
		kit.ListHead(c, k, "Machines", nil)
		for i, m := range a.Status.Machines {
			ink := k.Muted
			if m.away() {
				ink = signColor("unreachable", k)
			}
			ui.Row(c.Key("machine:"+strconv.Itoa(i))).Padding(0, kit.ListEdge).Gap(kit.Space8).AlignItems(ui.Start).Children(func() {
				ui.Text(c, m.Name).FontSize(kit.Meta.Size).SingleLine().Ellipsis("…").MaxWidth(machineNameMax)
				ui.Text(c, m.line(a.now())).FontSize(kit.Meta.Size).TextColor(ink).FontFeatures("tnum").Grow(1).MinWidth(0)
			})
		}
	})
}

func (m Machine) away() bool { return m.State == "unreachable" || m.NeedsUpdate }

func (m Machine) since(now time.Time) string {
	t, ok := parseAt(m.LastSeen)
	switch {
	case !ok:
		return ""
	case t.Format(time.DateOnly) != now.Local().Format(time.DateOnly):
		return t.Format("Jan 2 15:04")
	}
	return t.Format("15:04")
}

func (m Machine) line(now time.Time) string {
	since := m.since(now)
	var line string
	switch {
	case m.NeedsUpdate:
		line = "needs update"
		if since != "" {
			line += ", not heard since " + since
		}
	case m.State == "unreachable":
		line = "unreachable"
		if since != "" {
			line += " since " + since
		}
	case m.State == "paired":
		line = "paired"
	case m.Working == 0:
		line = "no worker"
	default:
		line = fmt.Sprintf("%d working", m.Working)
	}
	switch {
	case !m.away() || m.OpenOrders == 0:
	case m.OpenOrders == 1:
		line += " · 1 order held"
	default:
		line += fmt.Sprintf(" · %d orders held", m.OpenOrders)
	}
	return line
}

func (a *App) unreachable(machine string) bool {
	return slices.ContainsFunc(a.Status.Machines, func(m Machine) bool { return m.Name == machine && m.State == "unreachable" })
}

const workerFocus = "work:"

func (a *App) openWorker(ref string) {
	fromBase, tab := isBase(a.Screen), a.Tab
	a.OpenRef(ref)
	if fromBase {
		a.focusBack, a.Tab, a.tabFor = workerFocus+ref, tab, ""
	}
}

func (a *App) workerRow(c *ui.Context, k kit.Colors, r TaskRow, parted bool) {
	state, word := workerWord(r)
	at := r.Attempt
	label := at.Ref + " on " + r.Ref + ": " + r.Title
	if at.Machine != "" {
		label += ", machine " + at.Machine
		if a.unreachable(at.Machine) {
			state, word = "wait", "Unreachable"
		}
	}
	grab := a.refocus == workerFocus+r.Ref
	if grab {
		a.refocus = ""
	}
	if kit.ListItem(c, k, kit.RowSpec{
		Key:    "work:" + r.Ref,
		Sign:   kit.Sign(stateIconName(state), kit.RowSign),
		Ink:    signColor(state, k),
		Title:  r.Title,
		Word:   word,
		Line:   joined(at.Ref, strings.TrimSpace(accountLabel(at.Harness, at.Account)+" "+at.Model), needAge(at.CreatedAt, a.now())),
		Time:   at.Machine,
		Parted: parted,
		Grab:   grab,
		Label:  word + " " + label,
		Menu:   a.refMenu(c, r.Ref, ""),
	}) {
		a.openWorker(r.Ref)
	}
}
