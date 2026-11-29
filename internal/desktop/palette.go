package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/atqamz/hand/internal/markdown"
)

const (
	commandHint  = "Go to t12, d5, a file…"
	commandMax   = 8
	commandWidth = 560
)

type commandState struct {
	open  bool
	text  string
	sel   int
	box   ui.Handle
	focus bool
}

type commandRow struct {
	lead, title, kind string
	run               func()
}

func (a *App) commandReady() bool {
	return a.boardShown()
}

func (a *App) openCommand() {
	if a.commandReady() {
		a.cmd = commandState{open: true, focus: true}
	}
}

type titled struct{ ref, title string }

func (a *App) commandKnown() []titled {
	var out []titled
	seen := map[string]bool{}
	add := func(ref, title string) {
		if ref != "" && !seen[ref] {
			seen[ref] = true
			out = append(out, titled{ref, title})
		}
	}
	for _, n := range a.Status.Needs.Items {
		title := n.Title
		if title == "" {
			title = n.Headline
		}
		add(needRef(n), title)
	}
	for _, g := range a.Tasks.Groups {
		for _, t := range g.Tasks {
			add(t.Ref, t.Title)
		}
	}
	return out
}

var refKinds = map[byte]string{'t': "Task", 'd': "Decision", 'a': "Attempt", 'r': "Report"}

func refPrefix(q string) bool {
	if q == "" || !strings.ContainsRune("tdar", rune(q[0])) {
		return false
	}
	for _, r := range q[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (a *App) commandRows(q string) []commandRow {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil
	}
	low := strings.ToLower(q)
	known := a.commandKnown()
	var rows []commandRow
	have := map[string]bool{}
	addRef := func(ref, title string) {
		if have[ref] || len(rows) >= commandMax-1 {
			return
		}
		have[ref] = true
		rows = append(rows, commandRow{lead: ref, title: title, kind: refKinds[ref[0]], run: func() { a.OpenRef(ref) }})
	}
	if refDigits(low) {
		title := ""
		for _, t := range known {
			if t.ref == low {
				title = t.title
			}
		}
		addRef(low, title)
	}
	if !strings.ContainsAny(q, " \t") && markdown.PathCode(q) {
		rows = append(rows, commandRow{lead: "doc", title: q, kind: "Document", run: func() { a.OpenDoc(q) }})
	}
	if refPrefix(low) {
		for _, t := range known {
			if strings.HasPrefix(t.ref, low) {
				addRef(t.ref, t.title)
			}
		}
	}
	for _, t := range known {
		if len(foldSpans(t.title, q)) > 0 {
			addRef(t.ref, t.title)
		}
	}
	return append(rows, commandRow{lead: "find", title: fmt.Sprintf("Search tasks for “%s”", q), kind: "Tasks", run: func() { a.OpenTaskSearch(q) }})
}

func (a *App) runCommand(rows []commandRow) {
	if a.cmd.sel < 0 || a.cmd.sel >= len(rows) {
		return
	}
	run := rows[a.cmd.sel].run
	a.cmd.open = false
	run()
}

func (a *App) commandSheet(c *ui.Context, k kit.Colors, p palette) {
	if !a.cmd.open {
		return
	}
	if !a.commandReady() {
		a.cmd.open = false
		return
	}
	st := &a.cmd
	rows := a.commandRows(st.text)
	st.sel = max(min(st.sel, len(rows)-1), 0)
	el := ui.DialogBase(c, &st.open, func(backdrop, panel ui.Element) {
		backdrop.Background(k.Backdrop)
		w, _ := c.Size()
		width := min(commandWidth, w-2*kit.Space16)
		panel.Absolute().Top(kit.Space24*2).Left((w-width)/2).Width(width).Background(k.BG).
			Border(1, k.LineStrong).Radius(kit.RadiusLG).Shadow(0, 8, 24, 0, k.Shadow).Label("Go to")
		keyCommand.on(panel, func() { st.open = false })
		panel.Children(func() {
			ui.Column(c).Padding(kit.Space12).Gap(kit.Space8).Children(func() {
				ui.TextInput(c, &st.text).Bind(&st.box).Placeholder(commandHint).Label("Go to a ref, a title or a document").
					FontSize(kit.Body.Size).FillWidth().
					OnTextKey(func(key ui.TextKey) bool {
						switch {
						case keyGoNext.is(key.Mods, key.Key):
							st.sel = min(st.sel+1, max(len(rows)-1, 0))
						case keyGoPrev.is(key.Mods, key.Key):
							st.sel = max(st.sel-1, 0)
						case keyGoOpen.is(key.Mods, key.Key):
							st.text = key.Text()
							rows = a.commandRows(st.text)
							a.runCommand(rows)
						default:
							return false
						}
						return true
					})
				if st.focus {
					st.focus = false
					st.box.Focus(c)
				}
				if st.text == "" {
					ui.Text(c, "A ref like t12, a task title, or a document path.").FontSize(kit.Meta.Size).TextColor(k.Muted)
					return
				}
				ui.Column(c).Label("Matches").Children(func() {
					for i, r := range rows {
						a.commandRow(c, k, i, r, i == st.sel)
					}
				})
			})
		})
	})
	if el.Dismissed() {
		st.open = false
	}
}

func (a *App) commandRow(c *ui.Context, k kit.Colors, i int, r commandRow, sel bool) {
	bg, fg := ui.Transparent, k.FG
	if sel {
		bg = k.AccentBG
	}
	el := ui.ButtonBase(c.Key(fmt.Sprintf("cmd:row:%d", i))).Height(kit.RowSM).Padding(0, kit.Space8).Gap(kit.Space12).
		AlignItems(ui.Center).Radius(kit.RadiusMD).Background(bg).Cursor(ui.CursorPointer).
		Label(r.kind + " " + r.lead + " " + r.title)
	el.Children(func() {
		ui.Text(c, r.lead).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(k.Muted).FontFeatures("tnum").SingleLine().Width(kit.RefWidth).Shrink(0)
		ui.Text(c, r.title).FontSize(kit.Body.Size).TextColor(fg).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		ui.Text(c, r.kind).FontSize(kit.Meta.Size).TextColor(k.Muted).SingleLine().Shrink(0)
	})
	if el.Clicked() {
		a.cmd.sel = i
		a.runCommand(a.commandRows(a.cmd.text))
	}
}
