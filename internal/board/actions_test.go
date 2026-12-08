package board_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/atqamz/hand/internal/board"
)

func TestGetNeverMutates(t *testing.T) {
	st := open(t)
	seed(t, st)
	h := board.New(st, token, board.Options{})
	if rec := request(h, "GET", "/report/r1/ack", nil, true); rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound && rec.Code != http.StatusGone {
		t.Fatalf("GET on an action = %d", rec.Code)
	}
	if r, _ := st.Report(context.Background(), 1); r.AckedAt != "" {
		t.Fatalf("GET acknowledged the report: %+v", r)
	}
}
