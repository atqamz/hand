package board

import (
	_ "embed"
	"io"
	"net/http"
	"strconv"
	"strings"
)

//go:embed landing.html
var landing []byte

const pagesOffText = "The Board has no web pages. Use Hand Desktop or the Android app.\n"

func pageGated(rest string) bool {
	return !apiPath(rest) && rest != "/alerts/feed" && rest != "/sw.js"
}

func navigation(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" {
		return mode == "navigate"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func pagesOff(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if navigation(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(landing)))
		_, _ = w.Write(landing)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusGone)
	_, _ = io.WriteString(w, pagesOffText)
}
