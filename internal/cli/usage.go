package cli

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	"github.com/atqamz/hand/internal/transcript"
	tokenusage "github.com/atqamz/hand/internal/usage"
)

func init() {
	commands["usage"] = cmdUsage
}

func cmdUsage(r *runner, args []string) error {
	fs := flags("usage")
	since := fs.String("since", "", "on or after this UTC date, YYYY-MM-DD; the day the attempt or session ended")
	by := fs.String("by", "", "group rows: task, model, role or account")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return usageError{fmt.Sprintf("usage: want at most one task argument, got %d", len(pos))}
	}
	var taskID int64
	if len(pos) == 1 {
		if taskID, err = parseID("t", pos[0]); err != nil {
			return err
		}
	}
	if *since != "" {
		if _, err := time.Parse(time.DateOnly, *since); err != nil {
			return usageError{fmt.Sprintf("usage: --since %q is not a date; want YYYY-MM-DD", *since)}
		}
	}
	switch *by {
	case "", "task", "model", "role", "account":
	default:
		return usageError{fmt.Sprintf("usage: --by %q; want task, model, role or account", *by)}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	entries, err := r.usageEntries(context.Background(), st)
	if err != nil {
		return err
	}
	entries = filterUsage(entries, taskID, *since)
	var d toon.Doc
	switch *by {
	case "task":
		usageByTask(&d, entries)
	case "model":
		usageByModel(&d, entries)
	case "role":
		usageByRole(&d, entries)
	case "account":
		usageByAccount(&d, entries)
	default:
		usageRows(&d, entries)
	}
	return r.print(&d)
}

type usageEntry struct {
	ref     string
	role    string
	harness string
	account string
	model   string
	taskID  int64
	kind    string
	id      int64
	endedAt string
	u       transcript.Usage
	known   bool
	unknown int
}

func usageID(kind string, id int64) string {
	return kind + ":" + strconv.FormatInt(id, 10)
}

func (r *runner) usageEntries(ctx context.Context, st *state.Store) ([]usageEntry, error) {
	stored, err := st.Usages(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]usageEntry, len(stored))
	for _, u := range stored {
		role := "worker"
		if u.Kind == state.UsageSupervisor {
			role = "supervisor"
		}
		byID[usageID(u.Kind, u.ID)] = usageEntry{
			ref:     u.Ref(),
			role:    role,
			model:   u.Model,
			taskID:  u.TaskID,
			kind:    u.Kind,
			id:      u.ID,
			endedAt: u.EndedAt,
			u:       transcript.Usage{Input: u.Input, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead, Output: u.Output},
			known:   true,
		}
	}
	rd := &transcript.Reader{Paths: r.transcriptPaths()}
	attempts, err := st.AllAttempts(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range attempts {
		key := usageID(state.UsageAttempt, a.ID)
		if _, ok := byID[key]; ok && !a.Live() {
			continue
		}
		e := usageEntry{
			ref:     state.AttemptRef(a.ID),
			role:    "worker",
			model:   a.Model,
			taskID:  a.TaskID,
			kind:    state.UsageAttempt,
			id:      a.ID,
			endedAt: a.EndedAt,
		}
		if a.Live() {
			u := tokenusage.Attempt(ctx, rd, r.env.Getenv, r.home, a)
			e.u, e.known = u, u.Known()
		}
		byID[key] = e
	}
	sups, err := st.Supervisors(ctx)
	if err != nil {
		return nil, err
	}
	type supGroup struct {
		live   *state.Supervisor
		latest state.Supervisor
	}
	groups := map[int64]*supGroup{}
	origins := map[string]int64{}
	for _, sup := range sups {
		origin := sup.ID
		if sup.Session != "" {
			if id, ok := origins[sup.Session]; ok {
				origin = id
			} else {
				origins[sup.Session] = sup.ID
			}
		}
		g := groups[origin]
		if g == nil {
			g = &supGroup{}
			groups[origin] = g
		}
		g.latest = sup
		if sup.Live() {
			copy := sup
			g.live = &copy
		}
	}
	for origin, g := range groups {
		key := usageID(state.UsageSupervisor, origin)
		if g.live != nil {
			u := tokenusage.Supervisor(ctx, rd, r.env.Getenv, r.home, *g.live)
			if _, ok := byID[key]; !ok || u.Known() {
				byID[key] = usageEntry{
					ref:     state.SupervisorRef(origin),
					role:    "supervisor",
					model:   g.live.Model,
					kind:    state.UsageSupervisor,
					id:      origin,
					endedAt: g.live.EndedAt,
					u:       u,
					known:   u.Known(),
				}
			}
			continue
		}
		if _, ok := byID[key]; ok {
			continue
		}
		byID[key] = usageEntry{
			ref:     state.SupervisorRef(origin),
			role:    "supervisor",
			model:   g.latest.Model,
			kind:    state.UsageSupervisor,
			id:      origin,
			endedAt: g.latest.EndedAt,
		}
	}
	ran := map[string][2]string{}
	for _, a := range attempts {
		ran[usageID(state.UsageAttempt, a.ID)] = [2]string{a.Harness, a.Account}
	}
	for origin, g := range groups {
		ran[usageID(state.UsageSupervisor, origin)] = [2]string{g.latest.Harness, g.latest.Account}
	}
	out := make([]usageEntry, 0, len(byID))
	for key, e := range byID {
		e.harness, e.account = ran[key][0], ran[key][1]
		if harness.AccountVar(e.harness) != "" {
			e.account = cmp.Or(e.account, state.DefaultAccount)
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(x, y usageEntry) int {
		if x.kind != y.kind {
			return strings.Compare(x.kind, y.kind)
		}
		return int(x.id - y.id)
	})
	return out, nil
}

func filterUsage(entries []usageEntry, taskID int64, since string) []usageEntry {
	out := entries[:0:0]
	for _, e := range entries {
		if taskID != 0 && e.taskID != taskID {
			continue
		}
		if since != "" && e.endedAt != "" && e.endedAt[:10] < since {
			continue
		}
		out = append(out, e)
	}
	return out
}

func usageNumbers(e usageEntry) [4]string {
	if !e.known {
		return [4]string{"unknown", "unknown", "unknown", "unknown"}
	}
	return [4]string{tokens(e.u.Input), tokens(e.u.CacheWrite), tokens(e.u.CacheRead), tokens(e.u.Output)}
}

func usageTotal(e usageEntry) string {
	if !e.known {
		return "unknown"
	}
	return tokens(e.u.Total())
}

var usageHeader = []string{"ref", "role", "model", "input", "cache write", "cache read", "output", "total"}

func usageRows(d *toon.Doc, entries []usageEntry) {
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		n := usageNumbers(e)
		rows = append(rows, []string{e.ref, e.role, e.model, n[0], n[1], n[2], n[3], usageTotal(e)})
	}
	d.Rows("usage", usageHeader, rows)
}

func usageGroupHeader(key string) []string {
	return append(strings.Split(key, "\x00"), "input", "cache write", "cache read", "output", "total")
}

func groupedUsage(entries []usageEntry, key func(usageEntry) string) map[string]usageEntry {
	out := map[string]usageEntry{}
	for _, e := range entries {
		k := key(e)
		g := out[k]
		if g.kind == "" {
			g = usageEntry{ref: k, kind: e.kind, model: e.model, taskID: e.taskID}
		}
		if e.known {
			g.u.Input += e.u.Input
			g.u.CacheWrite += e.u.CacheWrite
			g.u.CacheRead += e.u.CacheRead
			g.u.Output += e.u.Output
			g.known = true
		} else {
			g.unknown++
		}
		out[k] = g
	}
	return out
}

func usageGroupRows(d *toon.Doc, key string, names []string, groups map[string]usageEntry) {
	header := usageGroupHeader(key)
	missing := slices.ContainsFunc(names, func(name string) bool { return groups[name].unknown > 0 })
	if missing {
		header = append(header, "unknown runs")
	}
	rows := make([][]string, 0, len(names))
	for _, name := range names {
		g := groups[name]
		n := usageNumbers(g)
		row := append(strings.Split(name, "\x00"), n[0], n[1], n[2], n[3], usageTotal(g))
		if missing {
			row = append(row, strconv.Itoa(g.unknown))
		}
		rows = append(rows, row)
	}
	d.Rows("usage", header, rows)
}

func usageByRole(d *toon.Doc, entries []usageEntry) {
	groups := groupedUsage(entries, func(e usageEntry) string { return e.role })
	roles := []string{}
	for _, role := range []string{"worker", "supervisor"} {
		if _, ok := groups[role]; ok {
			roles = append(roles, role)
		}
	}
	usageGroupRows(d, "role", roles, groups)
}

func usageByAccount(d *toon.Doc, entries []usageEntry) {
	groups := groupedUsage(entries, func(e usageEntry) string { return e.harness + "\x00" + e.account })
	usageGroupRows(d, "harness\x00account", slices.Sorted(maps.Keys(groups)), groups)
}

func usageByModel(d *toon.Doc, entries []usageEntry) {
	groups := groupedUsage(entries, func(e usageEntry) string { return e.model })
	usageGroupRows(d, "model", slices.Sorted(maps.Keys(groups)), groups)
}

func usageByTask(d *toon.Doc, entries []usageEntry) {
	groups := groupedUsage(entries, func(e usageEntry) string {
		if e.kind == state.UsageSupervisor {
			return "supervisor"
		}
		return state.TaskRef(e.taskID)
	})
	names := []string{}
	if _, ok := groups["supervisor"]; ok {
		names = append(names, "supervisor")
	}
	var tasks []int64
	seen := map[int64]bool{}
	for _, e := range entries {
		if e.kind == state.UsageAttempt && !seen[e.taskID] {
			seen[e.taskID] = true
			tasks = append(tasks, e.taskID)
		}
	}
	slices.Sort(tasks)
	for _, id := range tasks {
		names = append(names, state.TaskRef(id))
	}
	usageGroupRows(d, "task", names, groups)
}

func usageTokens(u state.Usage) string {
	return fmt.Sprintf("%s (input %s, cache write %s, cache read %s, output %s)",
		tokens(u.Total()), tokens(u.Input), tokens(u.CacheWrite), tokens(u.CacheRead), tokens(u.Output))
}
func (r *runner) taskUsage(ctx context.Context, st *state.Store, taskID int64) (state.Usage, bool, int) {
	u, err := st.TaskUsage(ctx, taskID)
	if err != nil {
		return state.Usage{}, false, 0
	}
	known := u.Known()
	rows, err := st.Usages(ctx)
	if err != nil {
		return state.Usage{}, false, 0
	}
	stored := map[int64]bool{}
	for _, row := range rows {
		if row.Kind == state.UsageAttempt {
			stored[row.ID] = true
		}
	}
	attempts, err := st.Attempts(ctx, taskID, math.MaxInt32)
	if err != nil {
		return state.Usage{}, false, 0
	}
	unknown := 0
	for _, a := range attempts {
		if a.Live() {
			if lu := r.attemptUsage(ctx, a); lu.Known() {
				u.Input += lu.Input
				u.CacheWrite += lu.CacheWrite
				u.CacheRead += lu.CacheRead
				u.Output += lu.Output
				known = true
				continue
			}
		}
		if !stored[a.ID] {
			unknown++
		}
	}
	return u, known, unknown
}

func (r *runner) attemptUsage(ctx context.Context, a state.Attempt) transcript.Usage {
	return tokenusage.Attempt(ctx, &transcript.Reader{Paths: r.transcriptPaths()}, r.env.Getenv, r.home, a)
}

func (r *runner) supervisorUsage(ctx context.Context, sup state.Supervisor) transcript.Usage {
	return tokenusage.Supervisor(ctx, &transcript.Reader{Paths: r.transcriptPaths()}, r.env.Getenv, r.home, sup)
}

func (r *runner) warnUsageError(ref string, err error) {
	if err != nil {
		r.warn("could not save usage for " + ref + ": " + err.Error())
	}
}

func (r *runner) storeAttemptUsage(ctx context.Context, st *state.Store, a state.Attempt) error {
	if a.Harness == "opencode" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	u := r.attemptUsage(ctx, a)
	if !u.Known() {
		return nil
	}
	return st.StoreUsage(ctx, state.Usage{
		Kind:       state.UsageAttempt,
		ID:         a.ID,
		TaskID:     a.TaskID,
		Model:      a.Model,
		EndedAt:    a.EndedAt,
		Input:      u.Input,
		CacheWrite: u.CacheWrite,
		CacheRead:  u.CacheRead,
		Output:     u.Output,
	})
}

func (r *runner) storeSupervisorUsage(ctx context.Context, st *state.Store, sup state.Supervisor) error {
	if sup.Harness == "opencode" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	u := r.supervisorUsage(ctx, sup)
	if !u.Known() {
		return nil
	}
	id, err := st.SupervisorOrigin(ctx, sup)
	if err != nil {
		id = sup.ID
	}
	return st.StoreUsage(ctx, state.Usage{
		Kind:       state.UsageSupervisor,
		ID:         id,
		Model:      sup.Model,
		EndedAt:    sup.EndedAt,
		Input:      u.Input,
		CacheWrite: u.CacheWrite,
		CacheRead:  u.CacheRead,
		Output:     u.Output,
	})
}
