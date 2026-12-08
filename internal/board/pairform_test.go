package board_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/board"
)

func pairFormTarget(method, path string, form url.Values) (string, string, bool) {
	if method != http.MethodPost || form == nil || !strings.HasSuffix(path, "/pair") {
		return "", "", false
	}
	raw, _ := json.Marshal(map[string]string{"code": form.Get("code"), "name": form.Get("name")})
	return strings.TrimSuffix(path, "pair") + "api/v1/pair", string(raw), true
}

func pairSessionCookies(status int, body string, https bool) (int, []*http.Cookie) {
	if status != http.StatusOK {
		return status, nil
	}
	var got struct{ Data board.APIPaired }
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Data.Fleets) == 0 {
		return status, nil
	}
	var out []*http.Cookie
	for _, f := range got.Data.Fleets {
		name := f.CookieName
		if https {
			name = "__Host-" + name
		}
		out = append(out, &http.Cookie{Name: name, Value: f.CookieValue, Path: "/", MaxAge: int(30 * 24 * time.Hour / time.Second), HttpOnly: true, Secure: https, SameSite: http.SameSiteLaxMode})
	}
	if len(out)+got.Data.Missed == 1 {
		return http.StatusSeeOther, out
	}
	return http.StatusOK, out
}

func pairRecorder(rec *httptest.ResponseRecorder, https bool) *httptest.ResponseRecorder {
	status, cookies := pairSessionCookies(rec.Code, rec.Body.String(), https)
	if cookies == nil {
		return rec
	}
	out := httptest.NewRecorder()
	for _, c := range cookies {
		http.SetCookie(out, c)
	}
	if status == http.StatusSeeOther {
		loc := "/"
		if id := strings.TrimPrefix(strings.TrimPrefix(cookies[0].Name, "__Host-"), "hand_phone_"); id != "" && id != cookies[0].Name {
			loc = "/" + id + "/"
		}
		out.Header().Set("Location", loc)
	}
	out.WriteHeader(status)
	_, _ = out.WriteString(rec.Body.String())
	return out
}

func pairSessionCookiesOr(rep peerReply, https bool) (int, []*http.Cookie) {
	status, cookies := pairSessionCookies(rep.Code, rep.Body, https)
	if cookies == nil {
		return rep.Code, rep.Cookies
	}
	return status, cookies
}
