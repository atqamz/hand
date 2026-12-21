package usage

import (
	"context"
	"path/filepath"
	"slices"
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

func Attempt(ctx context.Context, rd *transcript.Reader, getenv func(string) string, home string, a state.Attempt) transcript.Usage {
	if rd == nil {
		return transcript.Usage{}
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	var id, dir string
	dir = home
	switch a.Harness {
	case "claude":
		id = argvValue(a.Argv, "--session-id")
	case "opencode":
		id = argvValue(a.Argv, "--session")
	case "commandcode", "omp":
		created, err := time.Parse(time.RFC3339Nano, a.CreatedAt)
		if err != nil || len(a.Argv) == 0 {
			return transcript.Usage{}
		}
		wd := a.Worktree
		if real, err := filepath.EvalSymlinks(wd); err == nil {
			wd = real
		}
		marker := a.Argv[len(a.Argv)-1]
		since := created.Truncate(time.Second)
		if a.Harness == "commandcode" {
			id, _ = harness.CommandCodeSession(harness.CommandCodeHome(getenv), wd, since, marker)
		} else {
			dir = harness.OmpAgent(getenv, a.Worktree)
			id, _ = harness.OmpSession(dir, wd, since, marker)
		}
	default:
		return transcript.Usage{}
	}
	if id == "" {
		return transcript.Usage{}
	}
	return read(ctx, rd, a.Harness, id, dir, !a.Live())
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
