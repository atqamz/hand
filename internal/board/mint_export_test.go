package board

import "net/http"

func MintForTest(h http.Handler) string {
	b := h.(*Board)
	code, _ := b.mint(b.now(), []string{b.fleetID()})
	return code
}
