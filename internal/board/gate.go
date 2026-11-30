package board

import (
	"io"
	"net/http"
	"strings"
)

const pagesOffText = "The Board's web pages are off. Use Hand Desktop or the Android app, or start the Board with HAND_WEB=1 to turn the pages back on for this release.\n"

func pageGated(rest string) bool {
	return !apiPath(rest) && rest != "/alerts/feed" && rest != "/sw.js" && !strings.HasPrefix(rest, "/static/")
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
		renderPage(w, pages, http.StatusOK, "landing.html", map[string]any{})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusGone)
	_, _ = io.WriteString(w, pagesOffText)
}
