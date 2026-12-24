package board

import (
	"net"
	"net/http"
	"sync"
)

func CloseUnusedOnShutdown(srv *http.Server) {
	var mu sync.Mutex
	var closing bool
	unused := map[net.Conn]struct{}{}
	srv.ConnState = func(c net.Conn, s http.ConnState) {
		mu.Lock()
		defer mu.Unlock()
		delete(unused, c)
		if s != http.StateNew {
			return
		}
		if closing {
			_ = c.Close()
			return
		}
		unused[c] = struct{}{}
	}
	srv.RegisterOnShutdown(func() {
		mu.Lock()
		defer mu.Unlock()
		closing = true
		for c := range unused {
			_ = c.Close()
		}
	})
}
