package desktop

import (
	"fmt"
	"strings"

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
		Parted: parted,
		Grab:   grab,
		Label:  word + " " + at.Ref + " on " + r.Ref + ": " + r.Title,
		Menu:   a.refMenu(c, r.Ref, ""),
	}) {
		a.openWorker(r.Ref)
	}
}
