package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	gcAge      = "30d"
	gcMaxRows  = 40
	gcWait     = time.Minute
	gcAskDraft = "Which of the old files in reports/ and shots/ can go? List them, then I will tell you which to delete."
)

type GCGroup struct {
	Path       string `json:"path"`
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	Oldest     string `json:"oldest"`
	Task       string `json:"task"`
	TaskStatus string `json:"task_status"`
	InUse      bool   `json:"in_use"`
	Reason     string `json:"reason"`
}

type GC struct {
	OlderThan  string    `json:"older_than"`
	Groups     []GCGroup `json:"groups"`
	TotalFiles int       `json:"total_files"`
	TotalBytes int64     `json:"total_bytes"`
	Digest     string    `json:"digest"`
}

type GCRequest struct {
	OlderThan   string   `json:"older_than"`
	Groups      []string `json:"groups"`
	ExpectFiles int      `json:"expect_files"`
	ExpectBytes int64    `json:"expect_bytes"`
	Digest      string   `json:"digest"`
}

type GCDone struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

type GCFailed struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

type GCRemoved struct {
	OlderThan    string     `json:"older_than"`
	Groups       []GCDone   `json:"groups"`
	RemovedFiles int        `json:"removed_files"`
	RemovedBytes int64      `json:"removed_bytes"`
	Failed       []GCFailed `json:"failed"`
	Receipt      string     `json:"-"`
	Warn         string     `json:"-"`
}

func (c *HTTPClient) GC(ctx context.Context, fleet, age string) (GC, error) {
	var out GC
	_, err := c.get(ctx, fleet, "/gc?older_than="+age, &out)
	return out, err
}

func (c *HTTPClient) GCRemove(ctx context.Context, fleet string, req GCRequest) (GCRemoved, error) {
	var out GCRemoved
	env, err := c.post(ctx, fleet, "/gc", req, &out)
	out.Receipt, out.Warn = env.Receipt, env.Warn
	return out, err
}

func (r *Router) GC(ctx context.Context, fleet, age string) (GC, error) {
	return route(r, fleet, func(m ReadModel) (GC, error) { return m.GC(ctx, fleet, age) })
}

func (r *Router) GCRemove(ctx context.Context, fleet string, req GCRequest) (GCRemoved, error) {
	return route(r, fleet, func(m ReadModel) (GCRemoved, error) { return m.GCRemove(ctx, fleet, req) })
}

type gcTick struct {
	g  GCGroup
	on bool
}

type gcState struct {
	fleet, title string
	data         GC
	ticks        []gcTick
	hidden       int
	loaded, old  bool
	checked      bool
	reading      bool
	gen          int
	err          string
	confirm      bool
	busy         bool
	note         string
	noteWarn     bool
}

func gcSize(n int64) string { return docSize(n) }

func gcCount(n int, bytes int64) string {
	noun := "files"
	if n == 1 {
		noun = "file"
	}
	return fmt.Sprintf("%d %s (%s)", n, noun, gcSize(bytes))
}

func (s *gcState) picked() (files int, bytes int64, paths []string) {
	for _, t := range s.ticks {
		if t.on {
			files += t.g.Files
			bytes += t.g.Bytes
			paths = append(paths, t.g.Path)
		}
	}
	return files, bytes, paths
}

func (a *App) loadGC(title string, keepNote bool) {
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	g := &a.gc
	note, warn := g.note, g.noteWarn
	same := g.fleet == a.Fleet.ID
	*g = gcState{fleet: a.Fleet.ID, title: title, gen: g.gen + 1, reading: true, old: same && g.old, checked: same && g.checked}
	if keepNote {
		g.note, g.noteWarn = note, warn
	}
	gen, fleet, model, first := g.gen, a.Fleet.ID, a.Model, !g.checked
	a.offThread(func(ctx context.Context) func() {
		old := false
		if first {
			if fs, err := model.Features(ctx, fleet); err == nil && !slices.Contains(fs, "gc") {
				old = true
			}
		}
		var data GC
		var err error
		if !old {
			data, err = model.GC(ctx, fleet, gcAge)
		}
		return func() {
			s := &a.gc
			if s.gen != gen {
				return
			}
			if a.Fleet.ID != fleet {
				*s = gcState{gen: s.gen}
				return
			}
			s.reading = false
			if first && (err == nil || old) {
				s.old, s.checked = old, true
			}
			if err != nil {
				s.err = friendly(err)
				return
			}
			s.loaded = true
			s.setData(data)
		}
	})
}

func (s *gcState) setData(data GC) {
	groups := slices.Clone(data.Groups)
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Bytes > groups[j].Bytes })
	s.data = data
	s.ticks, s.hidden = nil, 0
	for i, g := range groups {
		if i >= gcMaxRows {
			s.hidden++
			continue
		}
		s.ticks = append(s.ticks, gcTick{g: g, on: !g.InUse})
	}
}

func (a *App) removeGC() {
	s := &a.gc
	files, bytes, paths := s.picked()
	if len(paths) == 0 || s.busy || a.recalled || a.Model == nil {
		return
	}
	req := GCRequest{OlderThan: s.data.OlderThan, Groups: paths, ExpectFiles: files, ExpectBytes: bytes, Digest: s.data.Digest}
	s.busy, s.confirm, s.note, s.noteWarn = true, false, "", false
	gen, fleet, model, title := s.gen, a.Fleet.ID, a.Model, s.title
	a.offThreadFor(gcWait, func(ctx context.Context) func() {
		out, err := model.GCRemove(ctx, fleet, req)
		var st Status
		var serr error
		if err == nil {
			st, serr = model.Status(ctx, fleet)
		}
		return func() {
			s := &a.gc
			if s.gen != gen {
				return
			}
			if a.Fleet.ID != fleet {
				*s = gcState{gen: s.gen}
				return
			}
			s.busy = false
			var api *APIError
			var unread *AppliedUnread
			switch {
			case errors.As(err, &unread):
				a.loadGC(title, true)
				a.gc.note, a.gc.noteWarn = "The Board took the delete but its answer could not be read; the list is read again.", true
				a.Reload()
			case errors.As(err, &api) && api.Status == 409:
				a.loadGC(title, true)
				a.gc.note, a.gc.noteWarn = "The files changed since the list was made. Nothing was deleted; the list is read again.", true
			case err != nil:
				s.note, s.noteWarn = "The delete did not go through: "+friendly(err), true
			default:
				text := out.Receipt
				if text == "" {
					text = "Deleted " + gcCount(out.RemovedFiles, out.RemovedBytes)
				}
				warn := out.Warn != "" || len(out.Failed) > 0
				if out.Warn != "" {
					text += ". " + out.Warn
				}
				if serr == nil {
					a.setStatus(st)
				}
				a.loadGC(title, true)
				a.gc.note, a.gc.noteWarn = text, warn
			}
		}
	})
}

func (a *App) gcNeedBody(c *ui.Context, k kit.Colors, p palette, need Need) bool {
	s := &a.gc
	if s.fleet != a.Fleet.ID || s.title != need.Title && !s.busy && !s.reading {
		a.loadGC(need.Title, s.fleet == a.Fleet.ID)
	}
	if s.old {
		return false
	}
	ui.Text(c, "Files in reports/ and shots/ not changed for "+gcAge+". Nothing is deleted until you confirm.").
		FontSize(kit.Body.Size).TextColor(k.Muted)
	switch {
	case s.err != "":
		ui.Text(c, s.err).FontSize(kit.Meta.Size).TextColor(p.fail)
		if kit.Button(c, k, "gc:retry", "Try again", 0, false) {
			a.loadGC(s.title, false)
		}
	case !s.loaded:
		ui.Text(c, "Listing old files…").FontSize(kit.Meta.Size).TextColor(p.neutral)
	default:
		a.gcList(c, k, p, need)
	}
	if s.note != "" {
		tone := p.pass
		if s.noteWarn {
			tone = p.fail
		}
		ui.Text(c, s.note).FontSize(kit.Meta.Size).TextColor(tone)
	}
	return true
}

func (a *App) gcList(c *ui.Context, k kit.Colors, p palette, need Need) {
	s := &a.gc
	ui.Text(c, fmt.Sprintf("%s in %d groups", gcCount(s.data.TotalFiles, s.data.TotalBytes), len(s.data.Groups))).
		FontSize(kit.Body.Size).Bold()
	ui.Column(c).Gap(kit.Space4).Children(func() {
		for i := range s.ticks {
			t := &s.ticks[i]
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Checkbox(c.Key("gc:"+t.g.Path), &t.on, t.g.Path).Disabled(s.busy)
				ui.Text(c, gcCount(t.g.Files, t.g.Bytes)+" · oldest "+at(t.g.Oldest)).
					FontSize(kit.Meta.Size).TextColor(p.neutral)
				if t.g.InUse {
					ui.Badge(c, "in use: "+t.g.Reason).Background(p.waitBG).TextColor(p.wait)
				}
			})
		}
	})
	if s.hidden > 0 {
		ui.Text(c, fmt.Sprintf("%d smaller groups are not listed and are never deleted from here.", s.hidden)).
			FontSize(kit.Meta.Size).TextColor(p.neutral)
	}
	files, bytes, paths := s.picked()
	if s.confirm {
		ui.Column(c).Gap(kit.Space6).Padding(kit.Space8).Radius(kit.RadiusMD).Background(p.waitBG).
			Border(1, p.wait).Label("confirm delete").Children(func() {
			ui.Text(c, fmt.Sprintf("Delete %s from %d groups older than %s? This cannot be undone.", gcCount(files, bytes), len(paths), s.data.OlderThan)).
				FontSize(kit.Meta.Size)
			ui.Row(c).Gap(kit.Space8).Children(func() {
				if a.pressed(c, kit.PrimaryElement(c, k, "gc:confirm", "Delete now", 110, s.busy || a.recalled), a.keysOf(need), "gc", &a.boardScroll.Handle) {
					a.removeGC()
				}
				if kit.Button(c, k, "gc:cancel", "Cancel", 96, false) {
					s.confirm = false
				}
			})
		})
		return
	}
	ui.Row(c).Gap(kit.Space8).Wrap().Children(func() {
		label := "Delete " + gcCount(files, bytes)
		if s.busy {
			label = "Deleting…"
		}
		if kit.PrimaryButton(c, k, "gc:delete", label, 0, s.busy || a.recalled || len(paths) == 0) {
			s.confirm = true
		}
		if kit.Button(c, k, "gc:ask", "Ask the supervisor", 0, false) {
			if a.Draft == "" {
				a.Draft = gcAskDraft
			}
			a.messageSupervisor()
		}
		if kit.Button(c, k, "gc:again", "List again", 0, s.busy || s.reading) {
			a.loadGC(s.title, false)
		}
	})
}
