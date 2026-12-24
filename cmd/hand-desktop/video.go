package main

import (
	"context"
	"os/exec"
	"time"

	"github.com/atqamz/hand/internal/gstreamer"
)

const videoCheckTimeout = 20 * time.Second

func videoParts(name string) gstreamer.Missing {
	inspect, err := exec.LookPath(gstreamer.Tool)
	if err != nil {
		return gstreamer.Missing{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), videoCheckTimeout)
	defer cancel()
	missing, _ := gstreamer.Check(ctx, inspect, gstreamer.OSRelease(), name)
	return missing
}
