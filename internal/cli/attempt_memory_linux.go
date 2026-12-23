package cli

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/state"
)

type memoryEvents struct{ oom, kills int64 }

func readMemoryEvents(group string) (e memoryEvents, ok bool) {
	b, err := os.ReadFile(filepath.Join(cgroupRoot, group, "memory.events"))
	if err != nil {
		return e, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		name, value, _ := strings.Cut(line, " ")
		switch n, _ := strconv.ParseInt(value, 10, 64); name {
		case "oom":
			e.oom = n
		case "oom_kill":
			e.kills = n
		}
	}
	return e, true
}

func (e memoryEvents) reachedSince(before memoryEvents) bool {
	return e.oom > before.oom && e.kills > before.kills
}

const sliceWindow = 15 * time.Second

type sliceWatch struct {
	group            string
	before, last     memoryEvents
	beforeAt, lastAt time.Time
	samples          int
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

func (s *sliceWatch) reached(now time.Time) bool {
	if s == nil || s.samples == 0 || max(now.Sub(s.beforeAt), now.Round(0).Sub(s.beforeAt.Round(0))) > sliceWindow {
		return false
	}
	e, ok := readMemoryEvents(s.group)
	return ok && e.reachedSince(s.before)
}

func (w *watcher) countMemory(ctx context.Context, live []state.Attempt) {
	for _, a := range live {
		group, ok := attemptGroup(w.r.fleet.ID, a)
		if !ok {
			continue
		}
		w.r.slice.group = path.Dir(group)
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

func commandEvents(group string) (memoryEvents, bool) {
	own, found := readMemoryEvents(group)
	all, ok := readMemoryEvents(path.Dir(group))
	return memoryEvents{oom: all.oom, kills: own.kills}, found && ok
}

func watchCommandMemory() func() bool {
	own, err := os.ReadFile(ownCgroup)
	if err != nil {
		return func() bool { return false }
	}
	group, inWorker := workerGroup(own)
	before, read := commandEvents(group)
	return func() bool {
		if !inWorker || !read {
			return false
		}
		now, ok := commandEvents(group)
		return ok && now.reachedSince(before)
	}
}
