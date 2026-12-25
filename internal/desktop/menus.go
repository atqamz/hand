package desktop

import (
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/viewlink"
)

func (a *App) viewLink(ref, task string) string {
	if a.Fleet.ID == "" || len(ref) < 2 || !strings.ContainsRune("tadr", rune(ref[0])) {
		return ""
	}
	for _, r := range ref[1:] {
		if r < '0' || r > '9' {
			return ""
		}
	}
	l := viewlink.Link{Fleet: a.Fleet.ID, Page: viewlink.Item}
	if ref[0] == 'r' {
		if task == "" {
			task, _ = a.reportTask(ref)
		}
		if task == "" {
			return ""
		}
		l.Ref, l.Report = task, ref
	} else {
		l.Ref = ref
	}
	out, err := viewlink.Format(l)
	if err != nil {
		return ""
	}
	return out
}

func openableRef(ref string) bool {
	if len(ref) < 2 {
		return false
	}
	switch ref[0] {
	case 't', 'a', 'd', 'r':
	default:
		return false
	}
	for _, r := range ref[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (a *App) refMenu(c *ui.Context, ref, task string) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		if ref == "" {
			return
		}
		if m.Item("Open").Chosen() {
			a.OpenRef(ref)
		}
		if m.Item("Copy " + ref).Chosen() {
			c.WriteClipboard(ref)
		}
		if link := a.viewLink(ref, task); link != "" {
			if m.Item("Copy link").Chosen() {
				c.WriteClipboard(link)
			}
		}
	}
}

func (a *App) linkPath(dest string) (string, bool) {
	if rel, ok := a.docRel(dest); ok {
		return a.fullDocPath(rel), true
	}
	if a.Screen == DocScreen {
		if rel, ok := a.docLink(dest); ok {
			return a.fullDocPath(rel), true
		}
	}
	return "", false
}

func selectableMenu(menu func(m *ui.Menu)) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		menu(m)
		m.Separator()
		m.EditItems()
	}
}

func (a *App) canFollow(dest string) bool {
	if dest == "" {
		return false
	}
	if a.Screen == DocScreen {
		if _, ok := a.docLink(dest); ok {
			return true
		}
	}
	if _, ok := refPath(a.Fleet.ID, dest); ok {
		return true
	}
	_, board := a.linkTarget(dest)
	return board
}

func (a *App) linkMenu(c *ui.Context, dest string) func(m *ui.Menu) {
	if ref, ok := refPath(a.Fleet.ID, dest); ok {
		return a.refMenu(c, ref, "")
	}
	if p, ok := a.linkPath(dest); ok {
		return func(m *ui.Menu) {
			if m.Item("Open").Chosen() {
				a.follow(c, dest)
			}
			if m.Item("Copy path").Chosen() {
				c.WriteClipboard(p)
			}
		}
	}
	if u, err := url.Parse(dest); err == nil && u.Host != "" && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && ui.SafeToOpen(dest) {
		return func(m *ui.Menu) {
			if m.Item("Open").Chosen() {
				a.follow(c, dest)
			}
			if m.Item("Copy link").Chosen() {
				c.WriteClipboard(dest)
			}
		}
	}
	return func(m *ui.Menu) {
		if dest == "" {
			return
		}
		if a.canFollow(dest) && m.Item("Open").Chosen() {
			a.follow(c, dest)
		}
		if m.Item("Copy link").Chosen() {
			c.WriteClipboard(dest)
		}
	}
}

func (a *App) needMenu(c *ui.Context, n Need) func(m *ui.Menu) {
	ref := n.Ref
	if ref == "" {
		ref = needRef(n)
	}
	return func(m *ui.Menu) {
		if m.Item("Open").Chosen() {
			if openableRef(ref) {
				a.OpenRef(ref)
			} else if items := a.visibleNeeds(); len(items) > 0 {
				a.showNeed(n, items)
			}
		}
		if ref != "" && m.Item("Copy "+ref).Chosen() {
			c.WriteClipboard(ref)
		}
		if link := a.viewLink(ref, n.Task); link != "" {
			if m.Item("Copy link").Chosen() {
				c.WriteClipboard(link)
			}
		}
	}
}

func (a *App) reportMenu(c *ui.Context, r Report) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		if m.Item("Open").Chosen() {
			a.openReport(r.Ref)
		}
		if m.Item("Copy " + r.Ref).Chosen() {
			c.WriteClipboard(r.Ref)
		}
		if link := a.viewLink(r.Ref, r.Task); link != "" {
			if m.Item("Copy link").Chosen() {
				c.WriteClipboard(link)
			}
		}
	}
}
