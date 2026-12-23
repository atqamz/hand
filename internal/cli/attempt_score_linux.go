package cli

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/atqamz/hand/internal/state"
)

const commandScore = 500

var procRoot = "/proc"

func raiseScore(proc *os.Root) {
	b, err := proc.ReadFile("oom_score_adj")
	if err != nil {
		return
	}
	if score, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && score < commandScore {
		_ = proc.WriteFile("oom_score_adj", []byte(strconv.Itoa(commandScore)), 0o600)
	}
}

func scoreCommand() {
	own, err := os.ReadFile(ownCgroup)
	if err != nil {
		return
	}
	if _, ok := workerGroup(own); !ok {
		return
	}
	proc, err := os.OpenRoot(filepath.Join(procRoot, "self"))
	if err != nil {
		return
	}
	defer proc.Close()
	raiseScore(proc)
}

func attemptGroup(fleetID string, a state.Attempt) (string, bool) {
	if a.PID <= 0 || a.RunnerID != 0 {
		return "", false
	}
	own, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(a.PID), "cgroup"))
	if err != nil {
		return "", false
	}
	group, ok := workerGroup(own)
	return group, ok && path.Base(group) == workerUnit(fleetID, a.ID, a.PID, a.StartMarker)
}

func markWorkerCommands(fleetID string, attempts []state.Attempt) {
	for _, a := range attempts {
		if a.Harness != "claude" && a.Harness != "codex" {
			continue
		}
		group, ok := attemptGroup(fleetID, a)
		if !ok {
			continue
		}
		procs, err := os.ReadFile(filepath.Join(cgroupRoot, group, "cgroup.procs"))
		if err != nil {
			continue
		}
		for _, field := range strings.Fields(string(procs)) {
			if pid, err := strconv.Atoi(field); err == nil && pid != a.PID {
				markCommand(pid, group)
			}
		}
	}
}

func markCommand(pid int, group string) {
	proc, err := os.OpenRoot(filepath.Join(procRoot, strconv.Itoa(pid)))
	if err != nil {
		return
	}
	defer proc.Close()
	own, err := proc.ReadFile("cgroup")
	if err != nil {
		return
	}
	if now, _ := workerGroup(own); now != group {
		return
	}
	stat, err := proc.ReadFile("stat")
	if err != nil {
		return
	}
	if f := bytes.Fields(stat[bytes.LastIndexByte(stat, ')')+1:]); len(f) > 4 && string(f[4]) == "0" {
		raiseScore(proc)
	}
}
