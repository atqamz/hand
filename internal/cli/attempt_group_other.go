//go:build !linux

package cli

import (
	"context"

	"github.com/atqamz/hand/internal/state"
)

func enterWorkerGroup(context.Context, []string, string, int64) error { return nil }

func (r *runner) endWorkerGroup(context.Context, state.Attempt) bool { return false }
