package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

func (a *App) tasksScreen(c *ui.Context, p palette) {
	ui.Column(c.Key("tasks")).Gap(kit.Space16).Children(func() { a.tasksBody(c, p) })
}

func (a *App) tasksBody(c *ui.Context, p palette) {
	field := func() ui.Element {
		return ui.SearchField(c, &a.TaskQuery).Label("Search tasks").Placeholder("Title, goal or ref")
	}
	ui.Row(c).Gap(10).Children(func() {
		if !a.narrow {
			ui.Text(c, "Tasks").FontSize(kit.Display.Size).Bold()
			ui.Spacer(c)
		}
		search := field()
		if a.narrow {
			search.Grow(1)
		} else {
			search.Width(240)
		}
		if search.FocusWithin() {
			a.typingIn = typingSearch
			a.sec.focusNext = false
		}
		if search.Submitted() {
			a.OpenTaskSearch(a.TaskQuery)
		}
	})
	msg := a.tasksReadErr()
	if msg != "" {
		a.errorCardFor(c, p, msg)
	}
	if len(a.Tasks.Groups) == 0 {
		switch {
		case msg != "" || a.statusBehind:
		case a.tasksRead:
			a.emptyCard(c, p, "No tasks", "The supervisor has not captured a task yet.")
		default:
			a.emptyCard(c, p, "Reading the tasks", "")
		}
		return
	}
	lines := boardLines(a.Tasks.Groups)
	_, h := c.Size()
	room := max(float32(taskRowH*8), h-taskRowH*6)
	a.taskTable(c, p, &a.taskList, lines, false).
		Height(min(float32(len(lines)+1)*taskRowH, room))
	if n := a.Tasks.Hidden; n > 0 {
		ui.Textf(c, "%d more %s not shown; use hand task list --status inbox,active,done,abandoned --limit 1000.", n, taskPlural(n)).
			FontSize(kit.Meta.Size).TextColor(p.neutral).Padding(kit.Space4, 0)
	}
}

const taskRowH = kit.Control

type taskLine struct {
	head      bool
	name      string
	count     int
	row       TaskRow
	depth     int
	under     string
	decisions int
	finished  string
}

func boardLines(groups []TaskGroup) []taskLine {
	var out []taskLine
	for _, g := range groups {
		if len(g.Tasks) == 0 {
			continue
		}
		out = append(out, taskLine{head: true, name: g.Name, count: g.Count})
		depths := taskDepths(g.Tasks)
		inGroup := make(map[string]bool, len(g.Tasks))
		for _, r := range g.Tasks {
			inGroup[r.Ref] = true
		}
		for i, r := range g.Tasks {
			l := taskLine{row: r, depth: depths[i]}
			if r.Parent != "" && (!inGroup[r.Parent] || r.Parent == r.Ref) {
				l.under = r.Parent
			}
			out = append(out, l)
		}
	}
	return out
}

func searchLines(groups []TaskSearchGroup) []taskLine {
	var out []taskLine
	for _, g := range groups {
		if len(g.Tasks) == 0 {
			continue
		}
		out = append(out, taskLine{head: true, name: g.Name, count: g.Count})
		for _, r := range g.Tasks {
			out = append(out, taskLine{row: r.TaskRow, under: r.Parent, decisions: r.OpenDecisions, finished: r.FinishedAt})
		}
	}
	return out
}

type taskColumn struct {
	kind string
	ui.TableColumn
}

const (
	taskTitleMin          = 200
	taskTitleWithActivity = 260
)

func (a *App) tableWidth(search bool) *float32 {
	if search {
		return &a.searchW
	}
	return &a.taskW
}

func (a *App) taskRoom(c *ui.Context, search bool) float32 {
	if got := *a.tableWidth(search); got > 0 {
		return got
	}
	w, _ := c.Size()
	return w
}

func (a *App) taskColumns(search bool, room float32, user map[string]float32) []taskColumn {
	cols := []taskColumn{
		{"state", ui.TableColumn{Title: "State", Width: 56, Fixed: true}},
		{"ref", ui.TableColumn{Title: "Ref", Width: kit.RefWidth + kit.Space20, Fixed: true}},
		{"title", ui.TableColumn{Title: "Title", MinWidth: taskTitleMin}},
	}
	if a.Status.Projects > 1 {
		cols = append(cols, taskColumn{"project", ui.TableColumn{Title: "Project", Width: 96, MinWidth: 72}})
	}
	tail := []taskColumn{{"delivered", ui.TableColumn{Title: "Delivered", Width: 104, MinWidth: 80}}}
	if search {
		tail = append(tail,
			taskColumn{"decisions", ui.TableColumn{Title: "Decisions", Width: 100, MinWidth: 60}},
			taskColumn{"finished", ui.TableColumn{Title: "Finished", Width: 84, MinWidth: 72}},
		)
	}
	activity := taskColumn{"activity", ui.TableColumn{Title: "Activity", Width: 132, MinWidth: 80}}
	title := float32(taskTitleWithActivity)
	if w, ok := user["title"]; ok {
		title = max(w, taskTitleMin)
	}
	least := activity.Width
	for _, col := range append(cols, tail...) {
		w := max(col.Width, col.MinWidth)
		if u, ok := user[col.kind]; ok && !col.Fixed {
			w = max(u, col.MinWidth)
		}
		if col.kind == "title" {
			w = title
		}
		least += w
	}
	if room >= least && title >= taskTitleWithActivity {
		cols = append(cols, activity)
	}
	return append(cols, tail...)
}

func (a *App) taskTable(c *ui.Context, p palette, st *ui.ListState, lines []taskLine, search bool) ui.Element {
	cols := a.taskColumns(search, a.taskRoom(c, search), st.Columns.Widths)
	heads := make([]ui.TableColumn, len(cols))
	for i, col := range cols {
		heads[i] = col.TableColumn
		heads[i].ID = col.kind
	}
	st.Header = func(i int) bool { return lines[i].head }
	st.Key = func(i int) any {
		if lines[i].head {
			return "group:" + lines[i].name
		}
		return lines[i].row.Ref
	}
	st.CellMenu = func(m *ui.Menu, row, col int) {
		if row < 0 || row >= len(lines) || lines[row].head {
			return
		}
		a.refMenu(c, lines[row].row.Ref, "")(m)
	}
	band := *c.Theme()
	band.Surface = p.panel
	var tbl ui.Element
	box := ui.Themed(c, &band).Background(ui.Transparent).Children(func() {
		tbl = ui.Table(c, st, heads, len(lines), func(i, col int) {
			l := lines[i]
			if l.head {
				a.taskGroupHead(c, p, l)
				return
			}
			a.taskCell(c, p, l, cols[col].kind)
		}).Label("Tasks")
	})
	if w, slot := box.Bounds().W, a.tableWidth(search); w > 0 && w != *slot {
		*slot = w
		c.Invalidate()
	}
	return tbl
}

func (a *App) taskGroupHead(c *ui.Context, p palette, l taskLine) {
	ui.Row(c).Gap(kit.Space6).AlignItems(ui.Center).Label("group " + l.name).Children(func() {
		ui.Text(c, l.name).FontSize(kit.Meta.Size).Bold().TextColor(p.neutral)
		ui.Badge(c, fmt.Sprint(l.count)).Background(p.neutralBG).TextColor(p.neutral).
			Label(fmt.Sprintf("%s %d", l.name, l.count))
	})
}

func (a *App) taskCell(c *ui.Context, p palette, l taskLine, kind string) {
	r := l.row
	menu := a.refMenu(c, r.Ref, "")
	switch kind {
	case "state":
		sign, word := a.taskSign(r, l.decisions)
		stateSign(c, kit.ColorsFor(p.dark), sign).Label("state " + word).ContextMenu(menu)
	case "ref":
		kit.Ref(c, r.Ref, p.accent).ContextMenu(menu)
	case "title":
		a.taskTitle(c, p, l)
	case "project":
		if r.Project != "" {
			ui.Badge(c, taskProject(r.Project)).Background(p.neutralBG).TextColor(p.neutral).
				Label("project " + r.Project).Tooltip(r.Project).MinWidth(0).ContextMenu(menu)
		}
	case "activity":
		ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
			if r.Attempt != nil {
				ui.Text(c, taskAttemptLine(r)).FontSize(kit.Meta.Size).TextColor(p.neutral).
					SingleLine().Ellipsis("…").MinWidth(0).ContextMenu(menu)
			}
			if r.Waits != nil {
				ui.Text(c, taskWaitsLine(*r.Waits)).FontSize(kit.Meta.Size).TextColor(p.neutral).
					SingleLine().Ellipsis("…").MinWidth(0).ContextMenu(menu)
			}
		})
	case "delivered":
		if r.Delivered != nil {
			a.taskDeliverable(c, p, *r.Delivered)
		}
	case "decisions":
		if n := l.decisions; n > 0 {
			ui.Badge(c, fmt.Sprintf("%d %s", n, decisionWord(n))).Background(p.decisionBG).TextColor(p.decision).
				Label(fmt.Sprintf("%d open %s", n, decisionWord(n))).Shrink(0).ContextMenu(menu)
		}
	case "finished":
		if l.finished != "" {
			ui.Text(c, taskClock(l.finished)).Font(kit.Mono).FontSize(kit.Meta.Size).
				TextColor(p.neutral).FontFeatures("tnum").SingleLine().ContextMenu(menu)
		}
	}
}

func (a *App) taskTitle(c *ui.Context, p palette, l taskLine) {
	r := l.row
	indent := float32(min(l.depth, 3)) * kit.Space20
	el := ui.ButtonBase(c.Key("task:"+r.Ref)).Height(taskRowH-2*c.Theme().Space(1.5)).Gap(kit.Space8).Padding(0, 0, 0, indent).
		AlignItems(ui.Center).Grow(1).MinWidth(0).Cursor(ui.CursorPointer).Label("task " + r.Ref)
	el.Children(func() {
		ui.Text(c, r.Title).FontSize(kit.Body.Size).SingleLine().Ellipsis("…").Grow(1).MinWidth(0).Tooltip(r.Title)
		if l.depth > 3 {
			ui.Textf(c, "depth %d", l.depth).FontSize(kit.Meta.Size).TextColor(p.neutral).SingleLine().Shrink(0)
		}
		if l.under != "" {
			a.taskLink(c, p, "under:"+r.Ref, l.under, "under "+l.under)
		}
		if r.Children > 0 {
			a.taskLink(c, p, "subs:"+r.Ref, r.Ref, fmt.Sprintf("%d %s", r.Children, taskSubtasks(r.Children)))
		}
	})
	if a.refocus == r.Ref {
		a.refocus = ""
		el.Focus()
	}
	if el.Clicked() {
		a.OpenRef(r.Ref)
	}
}

func (a *App) taskLink(c *ui.Context, p palette, key, ref, text string) {
	el := ui.ButtonBase(c.Key(key)).Cursor(ui.CursorPointer).Shrink(0).MinWidth(kit.Space12).Label(text)
	el.Children(func() {
		ui.Text(c, text).FontSize(kit.Meta.Size).TextColor(p.accent).FixedLineHeight(kit.Meta.Line).SingleLine()
	})
	if el.Clicked() {
		a.OpenRef(ref)
	}
}

func taskState(r TaskRow) string {
	switch r.Status {
	case "done", "abandoned", "inbox":
		return r.Status
	}
	return r.State
}

func (a *App) taskSign(r TaskRow, decisions int) (sign, word string) {
	state := taskState(r)
	if state != "waiting" {
		return state, stateWord(state)
	}
	if decisions > 0 {
		return "decision", "decision"
	}
	sign, word = "wait", state
	for _, n := range a.Status.Needs.Items {
		switch {
		case n.Task != r.Ref:
		case n.Kind == "decision":
			return n.Kind, n.Kind
		case n.Kind == "report":
			sign, word = n.Kind, n.Kind
		}
	}
	return sign, word
}

func (a *App) taskDeliverable(c *ui.Context, p palette, d Deliverable) {
	if d.Kind == "file" {
		color := p.neutral
		if d.Href != "" {
			color = p.accent
		}
		ui.Text(c, "file: "+taskFileBase(d.Ref)).Font(kit.Mono).FontSize(kit.Meta.Size).
			TextColor(color).SingleLine().Ellipsis("…").MinWidth(0).Tooltip(d.Ref)
		return
	}
	ui.Badge(c, d.Kind).Background(ui.Transparent).TextColor(p.accent).Border(1, p.line).
		Label("deliverable " + d.Kind).Shrink(0)
}

func taskAttemptLine(r TaskRow) string {
	a := r.Attempt
	word := r.Agent
	if word == "" {
		word = a.Status
	}
	parts := []string{a.Ref, accountLabel(a.Harness, a.Account)}
	if a.Model != "" {
		parts = append(parts, a.Model)
	}
	line := strings.Join(parts, " ")
	if word != "" {
		line += " · " + word
	}
	return line
}

func taskWaitsLine(w Waits) string {
	line := "Waits until " + taskDay(w.Due)
	if w.Note != "" {
		line += ": " + w.Note
	}
	return line
}

func taskDay(at string) string {
	t, ok := parseAt(at)
	if !ok {
		return at
	}
	return t.Format("Jan 2")
}

func taskProject(name string) string {
	const max = 24
	runes := []rune(name)
	if len(runes) <= max {
		return name
	}
	return string(runes[:max-1]) + "…"
}

func taskSubtasks(n int) string {
	if n == 1 {
		return "sub-task"
	}
	return "sub-tasks"
}

func taskDepths(rows []TaskRow) []int {
	depths := make([]int, len(rows))
	at := make(map[string]int, len(rows))
	for i, r := range rows {
		if j, ok := at[r.Parent]; ok && r.Parent != r.Ref {
			depths[i] = depths[j] + 1
		}
		at[r.Ref] = i
	}
	return depths
}

func taskFileBase(p string) string {
	p = strings.TrimRight(p, `\/`)
	return p[strings.LastIndexAny(p, `\/`)+1:]
}

func taskPlural(n int) string {
	if n == 1 {
		return "task is"
	}
	return "tasks are"
}
