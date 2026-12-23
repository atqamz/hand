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
