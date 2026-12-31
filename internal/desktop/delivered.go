package desktop

import (
	"cmp"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const deliveredFocus = "done:"

func (a *App) deliveredToday() (rows []TaskRow, more bool) {
	if !a.allClear() || !a.tasksRead || a.tasksErr != "" {
		return nil, false
	}
	y, m, d := a.now().Local().Date()
	seen := map[string]bool{}
	finished, today := 0, 0
	for _, g := range a.Tasks.Groups {
		for _, r := range g.Tasks {
			t, ok := parseAt(r.FinishedAt)
			if !ok || seen[r.Ref] {
				continue
			}
			seen[r.Ref] = true
			finished++
			if ty, tm, td := t.Date(); ty != y || tm != m || td != d {
				continue
			}
			today++
			if r.Status == "done" && r.Delivered != nil {
				rows = append(rows, r)
			}
		}
	}
	slices.SortStableFunc(rows, func(x, y TaskRow) int {
		xt, _ := parseAt(x.FinishedAt)
		yt, _ := parseAt(y.FinishedAt)
		return yt.Compare(xt)
	})
	return rows, today == finished && a.Tasks.FinishedCount > finished
}

func deliveredWhat(d Deliverable) string {
	if d.Kind == "file" {
		return taskFileBase(d.Ref)
	}
	u, err := url.Parse(d.Ref)
	if err != nil || u.Host == "" {
		return cmp.Or(d.Ref, d.Kind)
	}
	switch last := path.Base(u.Path); d.Kind {
	case "PR":
		return "PR #" + last
	case "MR":
		return "MR !" + last
	}
	return u.Host + strings.TrimSuffix(u.Path, "/")
}

func (a *App) deliveredList(c *ui.Context, k kit.Colors) {
	rows, more := a.deliveredToday()
	if len(rows) == 0 && !more {
		return
	}
	ui.Column(c).Shrink(0).Gap(kit.Space2).Label("Delivered today").Children(func() {
		kit.ListHead(c, k, "Delivered today", nil)
		ui.Column(c).AlignItems(ui.Stretch).Padding(0, kit.Space8).Children(func() {
			for i, r := range rows {
				a.deliveredRow(c, k, r, i < len(rows)-1)
			}
		})
		if more {
			ui.Row(c).Padding(0, kit.Space12).Children(func() {
				if kit.TextButton(c, k, "delivered:more", "More in Tasks") {
					a.Show(TasksScreen)
				}
			})
		}
	})
}

func (a *App) deliveredRow(c *ui.Context, k kit.Colors, r TaskRow, parted bool) {
	key, at, what := deliveredFocus+r.Ref, taskClock(r.FinishedAt), deliveredWhat(*r.Delivered)
	grab := a.refocus == key
	if grab {
		a.refocus = ""
	}
	if kit.ListItem(c, k, kit.RowSpec{
		Key:    key,
		Title:  r.Title,
		Strong: true,
		Time:   at,
		Line:   what,
		Parted: parted,
		Grab:   grab,
		Label:  "Delivered " + r.Ref + " at " + at + ": " + r.Title + ", " + what,
		Menu:   a.refMenu(c, r.Ref, ""),
		At:     a.rowAt(key),
	}) && a.stood() {
		a.openDelivered(c, r)
	}
}

func (a *App) openDelivered(c *ui.Context, r TaskRow) {
	screen, tab := a.Screen, a.Tab
	if dest, board := a.deliveredTarget(*r.Delivered); dest != "" {
		a.openTarget(c, dest, board)
	} else {
		a.OpenRef(r.Ref)
	}
	if isBase(screen) && a.Screen != screen {
		a.focusBack, a.Tab, a.tabFor = deliveredFocus+r.Ref, tab, ""
	}
}
