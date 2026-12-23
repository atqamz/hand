//go:build linux

package cli

import (
	"context"
	"os"
	"time"

	"github.com/atqamz/hand/internal/state"
)

var (
	GroupWait  = &groupWait
	OwnCgroup  = &ownCgroup
	EnterGroup = enterWorkerGroup
)

func init() {
	cgroupRoot = "/"
	if d, err := time.ParseDuration(os.Getenv("HAND_TEST_GROUP_WAIT")); err == nil {
		groupWait = d
	}
}

func EndGroup(environ []string, fleetID string, a state.Attempt) bool {
	r := &runner{env: Env{Environ: func() []string { return environ }}, fleet: state.Fleet{ID: fleetID}}
	return r.endWorkerGroup(context.Background(), a)
}
