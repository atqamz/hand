package desktop

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/atqamz/hand/internal/taskscope"
)

type taskChip struct{ Key, Label string }

const (
	taskStatusDefault  = "open"
	taskStatusFinished = "finished"
	taskStatusAll      = "all"
)

func (a *App) openTasks() {
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	if a.SearchStatus == "" {
		a.SearchStatus = taskStatusDefault
	}
	a.projectsFor = ""
	a.projectsWait = retryWait{}
	a.loadProjects()
	a.SearchQuery = a.formQuery(1)
	a.runTaskSearch(false)
}

func (a *App) OpenTaskSearch(q string) {
	a.SearchQ = strings.TrimSpace(q)
	a.SearchStatus, a.SearchProject = taskStatusDefault, ""
	a.SearchSince, a.SearchUntil = "", ""
	if a.Screen == TasksScreen {
		a.SearchNow()
		return
	}
	a.Show(TasksScreen)
}

func (a *App) SearchNow() {
	a.searched = true
	a.SearchQuery = a.formQuery(1)
	a.runTaskSearch(false)
}

func (a *App) SearchPage(page int) {
	if page < 1 {
		return
	}
	a.SearchQuery.Page = page
	a.runTaskSearch(false)
}

func (a *App) refreshTaskSearch() {
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	if a.SearchBusy {
		a.searchAgain = true
		return
	}
	a.runTaskSearch(true)
}

func (a *App) retryProjects() {
	if a.waiting(a.projectsWait) {
		return
	}
	a.loadProjects()
}

func searchRetriable(err error) bool {
	var api *APIError
	if !errors.As(err, &api) {
		return true
	}
	return api.Status < 400 || api.Status >= 500 ||
		api.Status == http.StatusRequestTimeout || api.Status == http.StatusTooManyRequests
}

func (a *App) retryStaleSearch() {
	if a.SearchBusy || a.waiting(a.searchWait) {
		return
	}
	a.runTaskSearch(true)
}

func (a *App) formQuery(page int) TaskSearchQuery {
	return TaskSearchQuery{
		Q:       strings.TrimSpace(a.SearchQ),
		Status:  a.SearchStatus,
		Project: a.SearchProject,
		Since:   strings.TrimSpace(a.SearchSince),
		Until:   strings.TrimSpace(a.SearchUntil),
		Page:    max(page, 1),
	}
}

func (a *App) runTaskSearch(quiet bool) {
	read, fleet := a.Model, a.Fleet.ID
	q := a.SearchQuery
	if q.Page < 1 {
		q.Page = 1
	}
	a.searchGen++
	gen, post := a.searchGen, a.Post
	a.SearchBusy = true
	if !quiet {
		a.Search = TaskSearch{}
		a.SearchErr, a.searchFor = "", TaskSearchQuery{}
		a.searchStale, a.searchStaleErr = false, ""
		a.searchWait, a.searchAgain = retryWait{}, false
	}
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	apply := func(s TaskSearch, err error) {
		if a.Fleet.ID != fleet || a.searchGen != gen {
			return
		}
		a.SearchBusy = false
		again := func() {
			if !a.searchAgain {
				return
			}
			a.searchAgain = false
			if a.Screen == TasksScreen {
				a.runTaskSearch(true)
			}
		}
		if err != nil {
			if !quiet {
				a.SearchErr, a.searchFor = friendly(err), TaskSearchQuery{}
			}
			if !searchRetriable(err) {
				a.searchStale, a.searchStaleErr = false, ""
				a.searchWait = retryWait{}
				again()
				return
			}
			a.searchStale, a.searchStaleErr = true, friendly(err)
			a.backOff(&a.searchWait)
			again()
			return
		}
		a.Search, a.SearchErr, a.searchFor = s, "", q
		a.searchStale, a.searchStaleErr = false, ""
		a.searchWait = retryWait{}
		again()
		a.SearchQuery.Page = s.Page
	}
	if post == nil {
		s, err := read.TaskSearch(ctx, fleet, q)
		cancel()
		apply(s, err)
		return
	}
	go func() {
		s, err := read.TaskSearch(ctx, fleet, q)
		cancel()
		post(func() { apply(s, err) })
	}()
}

func (a *App) loadProjects() {
	if a.Model == nil || a.Fleet.ID == "" || a.projectsFor == a.Fleet.ID {
		return
	}
	read, fleet, post := a.Model, a.Fleet.ID, a.Post
	a.projectsFor = fleet
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	apply := func(p Projects, err error) {
		if a.Fleet.ID != fleet {
			return
		}
		if err != nil {
			a.projectsFor = ""
			a.backOff(&a.projectsWait)
			return
		}
		a.Projects = p
		a.projectsWait = retryWait{}
	}
	if post == nil {
		p, err := read.Projects(ctx, fleet)
		cancel()
		apply(p, err)
		return
	}
	go func() {
		p, err := read.Projects(ctx, fleet)
		cancel()
		post(func() { apply(p, err) })
	}()
}

func (a *App) taskChips() []taskChip {
	q := a.SearchQuery
	var out []taskChip
	if q.Q != "" {
		out = append(out, taskChip{"q", clipTaskChip(`Search “` + q.Q + `”`)})
	}
	if q.Status != "" && q.Status != taskStatusDefault {
		out = append(out, taskChip{"status", clipTaskChip("Status " + taskStatusLabel(q.Status))})
	}
	if q.Project != "" {
		out = append(out, taskChip{"project", clipTaskChip("Project " + q.Project)})
	}
	if q.Since != "" {
		out = append(out, taskChip{"since", clipTaskChip("Since " + q.Since)})
	}
	if q.Until != "" {
		out = append(out, taskChip{"until", clipTaskChip("Until " + q.Until)})
	}
	return out
}

func (a *App) resetTaskForm() {
	a.SearchQ, a.SearchStatus, a.SearchProject = "", taskStatusDefault, ""
	a.SearchSince, a.SearchUntil = "", ""
	a.searched = false
}

func (a *App) syncTaskForm() {
	a.SearchQ, a.SearchStatus, a.SearchProject = a.SearchQuery.Q, a.SearchQuery.Status, a.SearchQuery.Project
	a.SearchSince, a.SearchUntil = a.SearchQuery.Since, a.SearchQuery.Until
}

func (a *App) dropTaskChip(key string) {
	a.syncTaskForm()
	switch key {
	case "q":
		a.SearchQ = ""
	case "status":
		a.SearchStatus = taskStatusDefault
	case "project":
		a.SearchProject = ""
	case "since":
		a.SearchSince = ""
	case "until":
		a.SearchUntil = ""
	}
	a.SearchNow()
}

func (a *App) clearTaskFilters() {
	a.resetTaskForm()
	a.SearchNow()
}

func clipTaskChip(s string) string {
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return s
}

func statusOptions() []kit.Option {
	return []kit.Option{
		{Value: taskStatusDefault, Label: "Open"},
		{Value: taskStatusFinished, Label: "Done"},
		{Value: taskStatusAll, Label: "All"},
	}
}

func taskStatusLabel(value string) string {
	for _, o := range statusOptions() {
		if o.Value == value {
			return o.Label
		}
	}
	return taskscope.Label(value)
}

func (a *App) projectOptions() []kit.Option {
	out := []kit.Option{{Value: "", Label: "All projects"}}
	for _, name := range a.Projects.Projects {
		out = append(out, kit.Option{Value: name, Label: name})
	}
	return out
}

func (a *App) tasksPage(c *ui.Context, k kit.Colors, p palette) {
	m := a.pageMargin(c)
	page := ui.Scroll(c).Key("tasks-scroll").Grow(1).Padding(kit.Space20, m, 32).
		TrackScroll(&a.searchScroll).Focusable().FocusRing(false).Label("Tasks")
	page.Children(func() {
		ui.Column(c).Gap(kit.Space16).Selectable().Children(func() {
			ui.Text(c, "Fleets / "+fleetName(a.Fleet)+" / tasks").FontSize(kit.Body.Size).TextColor(p.neutral)
			ui.Text(c, "Tasks").FontSize(kit.Display.Size).Bold()
			a.taskFilters(c, k, p)
			if a.taskListShown() {
				a.tasksScreen(c, p)
				return
			}
			a.taskSummary(c, k, p)
			a.taskResults(c, k, p)
		})
	})
}

func (a *App) taskListShown() bool {
	q := a.SearchQuery
	return !a.searched && q.Q == "" && q.Project == "" && q.Since == "" && q.Until == "" && q.Page <= 1 &&
		(q.Status == "" || q.Status == taskStatusDefault)
}

func (a *App) taskFilters(c *ui.Context, k kit.Colors, p palette) {
	ui.Column(c).Gap(kit.Space8).Padding(kit.Space12).Radius(kit.RadiusLG).
		Background(k.Panel).Border(1, p.line).Children(func() {
		ui.Row(c).Gap(kit.Space8).Children(func() {
			field := ui.SearchField(c, &a.SearchQ).Grow(1).Height(kit.Control).
				Label("Search tasks").Placeholder("Title, goal or ref")
			a.trackField(field)
			submitted := field.Submitted()
			if kit.PrimaryButton(c, k, "tasks:search", "Search", 96, a.SearchBusy) || submitted {
				a.SearchNow()
			}
		})
		fields := func() {
			ui.Column(c).Grow(1).MinWidth(140).Children(func() {
				opts := statusOptions()
				if a.SearchStatus != "" && !slices.ContainsFunc(opts, func(o kit.Option) bool { return o.Value == a.SearchStatus }) {
					opts = append(opts, kit.Option{Value: a.SearchStatus, Label: taskStatusLabel(a.SearchStatus)})
				}
				kit.SelectLabel(c, k, "Status", &a.SearchStatus, opts)
			})
			if len(a.Projects.Projects) > 1 {
				ui.Column(c).Grow(1).MinWidth(140).Children(func() {
					kit.SelectLabel(c, k, "Project", &a.SearchProject, a.projectOptions())
				})
			}
			kit.Field(c, k, "Since", "YYYY-MM-DD", &a.SearchSince)
			kit.Field(c, k, "Until", "YYYY-MM-DD", &a.SearchUntil)
		}
		if a.narrow {
			ui.Column(c).Gap(kit.Space8).Children(fields)
			return
		}
		ui.Row(c).Gap(kit.Space8).Children(fields)
	})
}

func (a *App) taskSummary(c *ui.Context, k kit.Colors, p palette) {
	if a.SearchErr != "" || a.searchFor != a.SearchQuery {
		return
	}
	chips := a.taskChips()
	ui.Row(c).MinHeight(24).AlignItems(ui.Center).Gap(kit.Space8).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).GapY(kit.Space4).AlignItems(ui.Center).Wrap().Children(func() {
			for _, chip := range chips {
				item := chip
				el := ui.ButtonBase(c.Key("tasks:chip:"+item.Key)).Height(kit.Badge+4).
					Padding(0, kit.Space8).Gap(kit.Space6).Radius(kit.RadiusPill).
					Background(p.accentBG).AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Label(item.Label)
				el.Children(func() {
					ui.Text(c, item.Label).FontSize(kit.Meta.Size).TextColor(p.accent).SingleLine()
					ui.Icon(c, kit.Icon("close")).Size(12, 12).TextColor(p.accent)
				})
				if el.Clicked() {
					a.dropTaskChip(item.Key)
				}
			}
		})
		if a.searchStale {
			ui.Text(c, "Stale · retrying").FontSize(kit.Meta.Size).TextColor(p.wait).
				MarginEnd(kit.Space4).Tooltip(a.searchStaleErr)
		}
		if len(chips) > 0 {
			if kit.TextButton(c, k, "tasks:clear-chips", "Clear") {
				a.clearTaskFilters()
			}
		}
		ui.Textf(c, "%d %s", a.Search.Total, taskCount(a.Search.Total)).FontSize(kit.Meta.Size).
			TextColor(p.neutral).SingleLine()
	})
}

func taskCount(n int) string {
	if n == 1 {
		return "task"
	}
	return "tasks"
}

func (a *App) taskResults(c *ui.Context, k kit.Colors, p palette) {
	if a.SearchErr != "" {
		ui.Column(c).Gap(kit.Space8).Padding(kit.Space16).Radius(kit.RadiusLG).
			Background(p.failBG).Border(1, p.fail).Children(func() {
			ui.Text(c, "The tasks could not be searched").FontSize(kit.Heading.Size).Bold().TextColor(p.fail)
			ui.Text(c, a.SearchErr).FontSize(kit.Body.Size)
			if kit.Button(c, k, "tasks:retry", "Retry", 100, false) {
				a.SearchNow()
			}
		})
		return
	}
	if a.searchFor != a.SearchQuery {
		if a.SearchBusy {
			ui.Text(c, "Searching…").FontSize(kit.Body.Size).TextColor(p.neutral)
		}
		return
	}
	if len(a.Search.Groups) == 0 {
		ui.Text(c, "No tasks match.").FontSize(kit.Body.Size).TextColor(p.neutral)
	}
	if lines := searchLines(a.Search.Groups); len(lines) > 0 {
		_, h := c.Size()
		a.taskTable(c, p, &a.searchList, lines, true).Height(max(float32(taskRowH*6), h-searchChrome))
	}
	a.taskPager(c, k, p)
}

func decisionWord(n int) string {
	if n == 1 {
		return "decision"
	}
	return "decisions"
}

func taskClock(at string) string {
	t, ok := parseAt(at)
	if !ok {
		return ""
	}
	return t.Format("15:04")
}

const searchChrome = 400

func (a *App) taskPager(c *ui.Context, k kit.Colors, p palette) {
	page, pages := a.Search.Page, a.Search.Pages
	if pages <= 1 && page <= 1 {
		return
	}
	ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
		if page > 1 && kit.Button(c, k, "tasks:prev", "Previous", 100, a.SearchBusy) {
			a.SearchPage(page - 1)
		}
		ui.Spacer(c)
		if page <= pages {
			ui.Textf(c, "Page %d of %d", page, pages).FontSize(kit.Meta.Size).TextColor(p.neutral).
				FontFeatures("tnum")
		}
		if page < pages && kit.Button(c, k, "tasks:next", "Next", 80, a.SearchBusy) {
			a.SearchPage(page + 1)
		}
	})
}
