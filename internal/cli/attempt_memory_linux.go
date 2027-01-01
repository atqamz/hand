package cli

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/state"
)

type memoryEvents struct{ oom, own, kills int64 }

func readCounters(group, file string) (map[string]int64, bool) {
	b, err := os.ReadFile(filepath.Join(cgroupRoot, group, file))
	if err != nil {
		return nil, false
	}
	counters := map[string]int64{}
	for _, line := range strings.Split(string(b), "\n") {
		name, value, _ := strings.Cut(line, " ")
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			counters[name] = n
		}
	}
	return counters, true
}

func readValue(group, file string) (uint64, bool) {
	b, err := os.ReadFile(filepath.Join(cgroupRoot, group, file))
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n, err == nil
}

func readMemoryEvents(group string) (memoryEvents, bool) {
	all, ok := readCounters(group, "memory.events")
	if !ok {
		return memoryEvents{}, false
	}
	e := memoryEvents{oom: all["oom"], own: all["oom"], kills: all["oom_kill"]}
	if local, ok := readCounters(group, "memory.events.local"); ok {
		e.own = local["oom"]
	}
	return e, true
}

func readRefusals(group string) (refused int64, limit uint64, ok bool) {
	events, ok := readCounters(group, "pids.events")
	if !ok {
		return 0, 0, false
	}
	limit, ok = readValue(group, "pids.max")
	if !ok {
		return 0, 0, false
	}
	if peak, ok := readValue(group, "pids.peak"); ok && peak < limit {
		return 0, limit, true
	}
	return events["max"], limit, true
}

const sliceWindow = 15 * time.Second

type sliceWatch struct {
	group            string
	before, last     memoryEvents
	beforeAt, lastAt time.Time
	samples          int
	told             map[string]bool
}

func (s *sliceWatch) sample(now time.Time) {
	if s.group == "" {
		return
	}
	e, ok := readMemoryEvents(s.group)
	if !ok {
		s.samples = 0
		return
	}
	s.before, s.last = s.last, e
	s.beforeAt, s.lastAt = s.lastAt, now
	if s.samples == 0 {
		s.before, s.beforeAt = e, now
	}
	s.samples++
}

func (s *sliceWatch) reached(now time.Time) string {
	if s == nil || s.samples == 0 || max(now.Sub(s.beforeAt), now.Round(0).Sub(s.beforeAt.Round(0))) > sliceWindow {
		return ""
	}
	e, ok := readMemoryEvents(s.group)
	switch {
	case !ok || e.oom <= s.before.oom || e.kills <= s.before.kills:
		return ""
	case e.own > s.before.own:
		return "the workers' memory limit was reached"
	}
	return "a worker's memory limit was reached"
}

func (w *watcher) countMemory(ctx context.Context, live []state.Attempt) {
	for _, a := range live {
		group, ok := attemptGroup(w.r.fleet.ID, a)
		if !ok {
			continue
		}
		w.r.slice.group = path.Dir(group)
		if w.workers {
			continue
		}
		w.noteCapped(ctx, a, group)
		e, ok := readMemoryEvents(group)
		if !ok || e.kills == 0 || e.kills == w.kills[group] {
			continue
		}
		if err := w.st.NoteAttemptMemory(ctx, a.ID, a.PID, e.kills); err == nil {
			w.kills[group] = e.kills
		}
	}
	w.r.slice.sample(w.r.env.Now())
}

type commandCounts struct {
	scope, shared memoryEvents
	refused       int64
}

func countCommand(group string) (c commandCounts, memory, tasks bool) {
	scope, found := readMemoryEvents(group)
	shared, ok := readMemoryEvents(path.Dir(group))
	c.scope, c.shared = scope, shared
	c.refused, _, tasks = readRefusals(group)
	return c, found && ok, tasks
}

func watchCommandLimits() func() []string {
	none := func() []string { return nil }
	own, err := os.ReadFile(ownCgroup)
	if err != nil {
		return none
	}
	group, inWorker := workerGroup(own)
	if !inWorker {
		return none
	}
	before, memory, tasks := countCommand(group)
	return func() []string {
		now, stillMemory, stillTasks := countCommand(group)
		var said []string
		if tasks && stillTasks && now.refused > before.refused {
			_, limit, _ := readRefusals(group)
			said = append(said, fmt.Sprintf("this worker's limit of %d processes and threads refused new ones", limit))
		}
		if !memory || !stillMemory || now.scope.kills <= before.scope.kills {
			return said
		}
		if now.scope.own > before.scope.own {
			which := "this worker's memory limit"
			if limit, ok := readValue(group, "memory.max"); ok {
				which += " of " + gib(limit)
			}
			said = append(said, which+" ended a process of this worker")
		}
		if now.shared.own > before.shared.own {
			said = append(said, "the workers' memory limit ended a process of this worker")
		}
		return said
	}
}
