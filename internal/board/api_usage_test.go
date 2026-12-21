package board_test

import (
	"context"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestAPITaskUsage(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	if err := fx.st.StoreUsage(ctx, state.Usage{Kind: state.UsageAttempt, ID: 1, TaskID: 1, Model: "sonnet", EndedAt: frozen.UTC().Format(time.RFC3339Nano), Input: 100, CacheWrite: 10, CacheRead: 20, Output: 30}); err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/t1")
	if detail.Usage == nil || !detail.Usage.Known || detail.Usage.Input != 100 || detail.Usage.CacheWrite != 10 || detail.Usage.CacheRead != 20 || detail.Usage.Output != 30 || detail.Usage.Total != 160 {
		t.Fatalf("usage = %+v", detail.Usage)
	}
}

func TestAPITaskUsageUnknownWithoutNumbers(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/t1")
	if detail.Usage == nil || detail.Usage.Known {
		t.Fatalf("usage = %+v, want present but unknown", detail.Usage)
	}
}
