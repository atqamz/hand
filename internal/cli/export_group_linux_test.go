//go:build linux

package cli

import (
	"context"
	"os"
	"time"

	"github.com/atqamz/hand/internal/state"
)

var (
	GroupWait          = &groupWait
	OwnCgroup          = &ownCgroup
	CgroupRoot         = &cgroupRoot
	ProcRoot           = &procRoot
	EnterGroup         = enterWorkerGroup
	LimitWorkers       = limitWorkers
	MarkWorkerCommands = markWorkerCommands
	Sysinfo            = &sysinfo
	CPUCount           = &cpuCount
)

func init() {
	cgroupRoot = "/"
	if own := os.Getenv("HAND_TEST_OWN_CGROUP"); own != "" {
		ownCgroup = own
	}
	if d, err := time.ParseDuration(os.Getenv("HAND_TEST_GROUP_WAIT")); err == nil {
		groupWait = d
	}
}

func EndGroup(environ []string, fleetID string, a state.Attempt) (bool, error) {
	r := &runner{env: Env{Environ: func() []string { return environ }}, fleet: state.Fleet{ID: fleetID}}
	return r.endWorkerGroup(context.Background(), a)
}

func MemoryCounter(fleetID string, st *state.Store, onRunner bool) func([]state.Attempt) {
	w := &watcher{r: &runner{env: Env{Now: time.Now}, fleet: state.Fleet{ID: fleetID}, slice: &sliceWatch{}}, st: st, kills: map[string]int64{}, workers: onRunner}
	return func(live []state.Attempt) { w.countMemory(context.Background(), live) }
}

func SliceReadings(slice string) (func(time.Time), func(time.Time) string) {
	s := &sliceWatch{group: slice}
	return s.sample, s.reached
}

var WallJumped = wallJumped
