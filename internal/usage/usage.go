package usage

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

func argvValue(argv []string, flag string) string {
	if i := slices.Index(argv, flag); i >= 0 && i+1 < len(argv) {
		return argv[i+1]
	}
	return ""
}

type session struct {
	harness string
	id      string
	dir     string
	folder  string
}

type Cache struct {
	mu       sync.RWMutex
	sessions map[int64]session
}

func resolveAttempt(a state.Attempt, getenv func(string) string, home string) (session, bool) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	s := session{harness: a.Harness, dir: home, folder: harness.AccountFolder(getenv, a.Harness, a.Account)}
	switch a.Harness {
	case "claude":
		s.id = argvValue(a.Argv, "--session-id")
	case "opencode":
		s.id = argvValue(a.Argv, "--session")
	case "commandcode", "omp":
		created, err := time.Parse(time.RFC3339Nano, a.CreatedAt)
		if err != nil || len(a.Argv) == 0 {
			return session{}, false
		}
		wd := a.Worktree
		if real, err := filepath.EvalSymlinks(wd); err == nil {
			wd = real
		}
		marker := a.Argv[len(a.Argv)-1]
		since := created.Truncate(time.Second)
		if a.Harness == "commandcode" {
			s.id, _ = harness.CommandCodeSession(harness.CommandCodeHome(getenv), wd, since, marker)
		} else {
			s.dir = harness.OmpAgent(getenv, a.Worktree)
			s.id, _ = harness.OmpSession(s.dir, wd, since, marker)
		}
	default:
		return session{}, false
	}
	return s, s.id != ""
}

func Attempt(ctx context.Context, rd *transcript.Reader, getenv func(string) string, home string, a state.Attempt) transcript.Usage {
	if rd == nil {
		return transcript.Usage{}
	}
	s, ok := resolveAttempt(a, getenv, home)
	if !ok {
		return transcript.Usage{}
	}
	rd.Prefer(s.id, s.folder)
	return read(ctx, rd, s.harness, s.id, s.dir, !a.Live())
}

func (c *Cache) Attempt(ctx context.Context, rd *transcript.Reader, getenv func(string) string, home string, a state.Attempt) transcript.Usage {
	if rd == nil {
		return transcript.Usage{}
	}
	c.mu.RLock()
	s, ok := c.sessions[a.ID]
	c.mu.RUnlock()
	if !ok {
		s, ok = resolveAttempt(a, getenv, home)
		if !ok {
			return transcript.Usage{}
		}
		c.mu.Lock()
		if c.sessions == nil {
			c.sessions = map[int64]session{}
		}
		if cached, exists := c.sessions[a.ID]; exists {
			s = cached
		} else {
			c.sessions[a.ID] = s
		}
		c.mu.Unlock()
	}
	rd.Prefer(s.id, s.folder)
	u := read(ctx, rd, s.harness, s.id, s.dir, !a.Live())
	c.mu.RLock()
	kept := c.sessions[a.ID] == s
	c.mu.RUnlock()
	if !kept {
		rd.Forget(s.harness, s.id)
	}
	return u
}

func (c *Cache) Forget(rd *transcript.Reader, live []state.Attempt) {
	ids := make(map[int64]bool, len(live))
	for _, a := range live {
		ids[a.ID] = true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, s := range c.sessions {
		if ids[id] {
			continue
		}
		delete(c.sessions, id)
		if rd != nil {
			rd.Forget(s.harness, s.id)
		}
	}
}

func Supervisor(ctx context.Context, rd *transcript.Reader, getenv func(string) string, home string, sup state.Supervisor) transcript.Usage {
	if rd == nil || sup.Session == "" {
		return transcript.Usage{}
	}
	switch sup.Harness {
	case "claude", "opencode", "omp", "commandcode":
	default:
		return transcript.Usage{}
	}
	dir := home
	if sup.Harness == "omp" {
		if getenv == nil {
			getenv = func(string) string { return "" }
		}
		dir = harness.OmpAgent(getenv, home)
	}
	if getenv != nil {
		rd.Prefer(sup.Session, harness.AccountFolder(getenv, sup.Harness, sup.Account))
	}
	return read(ctx, rd, sup.Harness, sup.Session, dir, !sup.Live())
}

func read(ctx context.Context, rd *transcript.Reader, name, id, dir string, ended bool) transcript.Usage {
	var err error
	if ended {
		_, err = rd.ReadEnded(ctx, name, id, dir)
	} else {
		_, err = rd.Read(ctx, name, id, dir)
	}
	if err != nil {
		return transcript.Usage{}
	}
	return rd.Usage(name, id)
}
