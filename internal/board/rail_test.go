package board_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

type railFleet struct {
	id, name, token string
	st              *state.Store
}

func railFleets(t *testing.T, names ...string) []railFleet {
	t.Helper()
	var out []railFleet
	for i, name := range names {
		st := open(t)
		f, err := st.RenameFleet(context.Background(), name)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, railFleet{id: f.ID, name: name, token: fmt.Sprintf("%032x", i+1), st: st})
	}
	return out
}

func railHost(fleets []railFleet, loopback bool, list func() ([]board.FleetLink, error)) *board.Host {
	byID := map[string]railFleet{}
	var all []board.FleetLink
	for _, f := range fleets {
		byID[f.id] = f
		all = append(all, board.FleetLink{ID: f.id, Name: f.name})
	}
	if list == nil {
		list = func() ([]board.FleetLink, error) { return all, nil }
	}
	return board.NewHost(board.HostOptions{
		Loopback: loopback,
		Resolve: func(id string) (string, error) {
			if _, ok := byID[id]; !ok {
				return "", state.ErrNotFound
			}
			return "/homes/" + id, nil
		},
		Open: func(id, _ string) (http.Handler, io.Closer, error) {
			f := byID[id]
			return board.New(f.st, f.token, board.Options{Base: "/" + id, Controls: loopback}), closer(func() error { return nil }), nil
		},
		List:  list,
		Valid: func(id, token string) bool { f, ok := byID[id]; return ok && f.token == token },
	})
}
