package cli_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/sidecar"
)

func peerRequest(t *testing.T, addr, preface, method, p string, body any, cookies []*http.Cookie) (int, string, error) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, "http://localhost"+p, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	if _, err := io.WriteString(conn, preface); err != nil {
		t.Fatal(err)
	}
	if err := req.Write(conn); err != nil {
		return 0, "", err
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		return 0, "", err
	}
	return res.StatusCode, string(out), nil
}

func peerCall(t *testing.T, peer, secret, method, p string, body any, cookies []*http.Cookie) (int, string) {
	t.Helper()
	status, out, err := peerRequest(t, peer, "HAND-PEER 1 "+peerID+" "+secret+"\n", method, p, body, cookies)
	if err != nil {
		t.Fatal(err)
	}
	return status, out
}

func TestOneLinkPairsAPhoneWithSeveralFleetsAndARevokeReachesEachThroughTheRealBoard(t *testing.T) {
	t.Parallel()
	a := newHarness(t)
	a.ok("init", "--name", "alpha")
	b := newHarness(t)
	b.vars = a.vars
	b.ok("init", "--name", "beta")
	c := newHarness(t)
	c.vars = a.vars
	c.ok("init", "--name", "gamma")
	tools := t.TempDir()
	fakebin.Install(t, tools, "hand-iroh", "sidecar", map[string]string{"log": filepath.Join(t.TempDir(), "log"), "version": sidecar.Version})
	a.vars["PATH"] = tools
	base, peer, _ := startPeerBoard(t, a, "--iroh")
	urlA, tokenA := fleetPage(t, base, a)
	urlB, tokenB := fleetPage(t, base, b)
	urlC, _ := fleetPage(t, base, c)
	idA, idB, idC := path.Base(urlA), path.Base(urlB), path.Base(urlC)
	raw, err := os.ReadFile(filepath.Join(a.vars["SECONDHAND_HOME"], "board.peer"))
	if err != nil {
		t.Fatal(err)
	}
	secret := strings.TrimSpace(string(raw))
	host := []*http.Cookie{hostCookie(urlA, tokenA), hostCookie(urlB, tokenB)}
	mint := func(fleets ...string) (*http.Response, phoneData, string) {
		return hostAPI(t, "POST", urlA, "/phone/app", map[string]any{"fleets": fleets}, tokenA, host)
	}
	if res, _, out := mint(idC); res.StatusCode != http.StatusForbidden {
		t.Fatalf("a code for a fleet the host holds no token for = %d:\n%s", res.StatusCode, out)
	}
	var res *http.Response
	var minted phoneData
	var out string
	eventually(t, func() bool {
		res, minted, out = mint(idB)
		return res.StatusCode != http.StatusConflict
	})
	if res.StatusCode != http.StatusOK || minted.Data.App == nil || len(minted.Data.App.Fleets) != 2 {
		t.Fatalf("no code for two fleets = %d:\n%s", res.StatusCode, out)
	}
	status, out := peerCall(t, peer, secret, "POST", "/"+idA+"/api/v1/pair", map[string]string{"code": regexp.MustCompile(`&c=([0-9A-Z]{10})`).FindStringSubmatch(minted.Data.App.Link)[1], "name": "Pixel"}, nil)
	var paired struct {
		Data struct {
			Fleets []struct {
				ID          string `json:"id"`
				CookieName  string `json:"cookie_name"`
				CookieValue string `json:"cookie_value"`
			} `json:"fleets"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &paired); err != nil || status != http.StatusOK || len(paired.Data.Fleets) != 2 {
		t.Fatalf("pair = %d:\n%s", status, out)
	}
	var phone []*http.Cookie
	for _, f := range paired.Data.Fleets {
		phone = append(phone, &http.Cookie{Name: f.CookieName, Value: f.CookieValue})
	}
	status, out = peerCall(t, peer, secret, "GET", "/api/v1/fleets", nil, phone)
	if status != http.StatusOK || !strings.Contains(out, `"name":"alpha"`) || !strings.Contains(out, `"name":"beta"`) || strings.Contains(out, "gamma") {
		t.Fatalf("the phone's fleets = %d:\n%s", status, out)
	}
	for id, want := range map[string]int{idA: http.StatusOK, idB: http.StatusOK, idC: http.StatusUnauthorized} {
		if got, _ := peerCall(t, peer, secret, "GET", "/"+id+"/api/v1/status", nil, phone); got != want {
			t.Fatalf("fleet %s on the phone = %d, want %d", id, got, want)
		}
	}
	_, list, out := hostAPI(t, "GET", urlA, "/phone", nil, "", host)
	if len(list.Data.Devices) != 1 || len(list.Data.Devices[0].Fleets) != 2 {
		t.Fatalf("the Companion list:\n%s", out)
	}
	revoke := map[string]any{"phone": list.Data.Devices[0].Phone}
	if res, _, out := hostAPI(t, "POST", urlA, "/phone/revoke", revoke, tokenA, host); res.StatusCode != http.StatusOK {
		t.Fatalf("revoke everywhere = %d:\n%s", res.StatusCode, out)
	}
	for _, id := range []string{idA, idB} {
		if got, _ := peerCall(t, peer, secret, "GET", "/"+id+"/api/v1/status", nil, phone); got != http.StatusForbidden {
			t.Fatalf("a revoked phone opens %s = %d", id, got)
		}
	}
	if res, after, out := hostAPI(t, "GET", urlA, "/phone", nil, "", host); res.StatusCode != http.StatusOK || !strings.Contains(out, `"devices":[]`) || len(after.Data.Devices) != 0 {
		t.Fatalf("the Companion list after a revoke everywhere:\n%s", out)
	}
}

func TestTheBoardUsesTheRunnersClockForAPairedPhone(t *testing.T) {
	t.Parallel()
	a := newHarness(t)
	a.now = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	a.ok("init", "--name", "alpha")
	tools := t.TempDir()
	fakebin.Install(t, tools, "hand-iroh", "sidecar", map[string]string{"log": filepath.Join(t.TempDir(), "log"), "version": sidecar.Version})
	a.vars["PATH"] = tools
	base, peer, _ := startPeerBoard(t, a, "--iroh")
	urlA, tokenA := fleetPage(t, base, a)
	idA := path.Base(urlA)
	raw, err := os.ReadFile(filepath.Join(a.vars["SECONDHAND_HOME"], "board.peer"))
	if err != nil {
		t.Fatal(err)
	}
	secret := strings.TrimSpace(string(raw))
	host := []*http.Cookie{hostCookie(urlA, tokenA)}
	var res *http.Response
	var minted phoneData
	var out string
	eventually(t, func() bool {
		res, minted, out = hostAPI(t, "POST", urlA, "/phone/app", map[string]any{"fleets": []string{idA}}, tokenA, host)
		return res.StatusCode != http.StatusConflict
	})
	if res.StatusCode != http.StatusOK || minted.Data.App == nil {
		t.Fatalf("no code for the fleet = %d:\n%s", res.StatusCode, out)
	}
	status, out := peerCall(t, peer, secret, "POST", "/"+idA+"/api/v1/pair", map[string]string{"code": regexp.MustCompile(`&c=([0-9A-Z]{10})`).FindStringSubmatch(minted.Data.App.Link)[1], "name": "Pixel"}, nil)
	var paired struct {
		Data struct {
			Fleets []struct {
				CookieName  string `json:"cookie_name"`
				CookieValue string `json:"cookie_value"`
			} `json:"fleets"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &paired); err != nil || status != http.StatusOK || len(paired.Data.Fleets) != 1 {
		t.Fatalf("pair = %d:\n%s", status, out)
	}
	phone := &http.Cookie{Name: paired.Data.Fleets[0].CookieName, Value: paired.Data.Fleets[0].CookieValue}
	if status, out := peerCall(t, peer, secret, "GET", "/api/v1/fleets", nil, []*http.Cookie{phone}); status != http.StatusOK {
		t.Fatalf("the phone's fleets on the runner's clock = %d:\n%s", status, out)
	}
	a.advance(90*24*time.Hour + time.Second)
	if status, out := peerCall(t, peer, secret, "GET", "/api/v1/fleets", nil, []*http.Cookie{phone}); status != http.StatusForbidden || !strings.Contains(out, "no longer paired") {
		t.Fatalf("the phone's fleets after 90 days = %d:\n%s", status, out)
	}
}
