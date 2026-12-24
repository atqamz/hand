//go:build !linux

package cli

import (
	"context"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func enterWorkerGroup(context.Context, []string, string, int64) error { return nil }

func (r *runner) endWorkerGroup(context.Context, state.Attempt) (bool, error) { return false, nil }

func limitWorkers(context.Context, []string) error { return nil }

func (r *runner) memoryLimit(context.Context) (level, note string) {
	return "info", "none: Hand limits workers on Linux only"
}

func scoreCommand() {}

func markWorkerCommands(string, []state.Attempt) {}

type sliceWatch struct{}

func (*sliceWatch) reached(time.Time) string { return "" }

func (w *watcher) countMemory(context.Context, []state.Attempt) {}

func watchCommandLimits() func() []string { return func() []string { return nil } }
