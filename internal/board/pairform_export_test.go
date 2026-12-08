package board

import (
	"context"
	"net/http"
)

func PairWithoutKey(h *Host, b *Board, w http.ResponseWriter, r *http.Request) {
	if h != nil {
		r = r.WithContext(context.WithValue(r.Context(), pairKey{}, h.pairIn))
	}
	b.apiPair(w, r)
}
