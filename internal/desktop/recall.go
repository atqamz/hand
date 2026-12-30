package desktop

import (
	"maps"
	"slices"
)

const seenEntries = 50

type seenBoard struct {
	status   Status
	tasks    Tasks
	timeline Timeline
}

func (a *App) saveBoard() {
	if !a.statusRead || !a.hasFleet(a.Fleet.ID) {
		return
	}
	tl := a.Timeline
	if more := len(tl.Entries) - seenEntries; more > 0 {
		tl.Entries, tl.Older = slices.Clone(tl.Entries[:seenEntries]), tl.Older+more
	}
	if a.boards == nil {
		a.boards = map[string]seenBoard{}
	}
	a.boards[a.Fleet.ID] = seenBoard{a.Status, a.Tasks, tl}
}

func (a *App) recallBoard() {
	b, ok := a.boards[a.Fleet.ID]
	a.Status, a.Tasks, a.Timeline = b.status, b.tasks, b.timeline
	a.statusRead, a.recalled, a.kept = ok, ok, ok
	a.statusBehind = false
	a.tasksRead, a.timelineRead = false, false
	a.tasksErr = ""
}

func (a *App) pruneBoards() {
	maps.DeleteFunc(a.boards, func(id string, _ seenBoard) bool { return !a.hasFleet(id) })
}

func (a *App) locked() bool { return a.Busy || a.recalled }

func (a *App) marked() bool {
	return a.recalled || a.kept && (!a.timelineRead || !a.tasksRead && a.underScreen() == BoardScreen)
}
