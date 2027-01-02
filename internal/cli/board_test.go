package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
)

func runBoard(t *testing.T, h *harness, addr ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	a := "127.0.0.1:0"
	if len(addr) > 0 {
		a = addr[0]
	}
	out, errOut, code := h.runCtx(ctx, "board", "--addr", a)
	if code != 0 {
		t.Fatalf("board exit %d: %s", code, errOut)
	}
	return out
}

func addrFile(h *harness) string { return filepath.Join(h.vars["SECONDHAND_HOME"], "board.addr") }

func startBoard(t *testing.T, h *harness, host string, extra ...string) (string, func() string) {
	t.Helper()
	base, stop, _ := startBoardLive(t, h, host, extra...)
	return base, stop
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func startBoardLive(t *testing.T, h *harness, host string, extra ...string) (string, func() string, func() string) {
	t.Helper()
	_ = os.Remove(addrFile(h))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan string, 1)
	var out bytes.Buffer
	var errOut syncBuffer
	go func() {
		env := h.env(&out, &errOut)
		env.Context = ctx
		cli.Run(append([]string{"board", "--addr", host + ":0"}, extra...), env)
		done <- out.String() + errOut.String()
	}()
	var addr string
	eventually(t, func() bool {
		b, err := os.ReadFile(addrFile(h))
		addr = strings.TrimSpace(string(b))
		return err == nil && addr != ""
	})
	stop := sync.OnceValue(func() string { cancel(); return <-done })
	t.Cleanup(func() { stop() })
	return "http://" + addr, stop, errOut.String
}

func fleetPage(t *testing.T, base string, h *harness) (string, string) {
	t.Helper()
	id := field(h.ok("init"), "id")
	res, err := http.Get(base + "/" + id + "/proof?nonce=x")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	b, err := os.ReadFile(filepath.Join(h.home, "board.token"))
	if err != nil {
		t.Fatal(err)
	}
	return base + "/" + id, strings.TrimSpace(string(b))
}

func login(t *testing.T, fleetURL, token string) (int, string) {
	t.Helper()
	req, err := http.NewRequest("GET", fleetURL+"/api/v1/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "hand_board_" + fleetURL[strings.LastIndex(fleetURL, "/")+1:], Value: token})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

func hostCookie(fleetURL, token string) *http.Cookie {
	return &http.Cookie{Name: "hand_board_" + fleetURL[strings.LastIndex(fleetURL, "/")+1:], Value: token}
}

func fleetList(t *testing.T, base string, cookies ...*http.Cookie) (int, string) {
	t.Helper()
	req, err := http.NewRequest("GET", base+"/api/v1/fleets", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}

func TestBoardPrintsTheHostAndKeepsAStableToken(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	out := runBoard(t, h)
	if !regexp.MustCompile(`board: "http://127\.0\.0\.1:[0-9]+/"`).MatchString(out) || strings.Contains(out, "token=") || !strings.Contains(out, "hand open") {
		t.Fatalf("board out = %q", out)
	}
	base, stop := startBoard(t, h, "127.0.0.1")
	fleetURL, token := fleetPage(t, base, h)
	info, err := os.Stat(filepath.Join(h.home, "board.token"))
	if err != nil || len(token) != 48 {
		t.Fatalf("token file = %v, %v, %d chars", info, err, len(token))
	}
	stop()
	base, _ = startBoard(t, h, "127.0.0.1")
	again, _ := fleetPage(t, base, h)
	if code, _ := login(t, again, token); code != http.StatusOK {
		t.Fatalf("the token changed across boards: %s login = %d", fleetURL, code)
	}
}

func TestBoardRejectsABadAddress(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	if _, _, code := h.run("board", "--addr", "not-an-address"); code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
}

func TestBoardFixesTokenPermissionsAndRefusesAMalformedToken(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	path := filepath.Join(h.home, "board.token")
	if err := os.WriteFile(path, []byte(strings.Repeat("a", 48)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base, stop := startBoard(t, h, "127.0.0.1")
	fleetURL, _ := fleetPage(t, base, h)
	if code, _ := login(t, fleetURL, strings.Repeat("a", 48)); code != http.StatusOK {
		t.Fatalf("existing token not reused: login = %d", code)
	}
	stop()
	id := fleetURL[strings.LastIndex(fleetURL, "/"):]
	for _, bad := range []string{"short", strings.Repeat("#", 48)} {
		if err := os.WriteFile(path, []byte(bad+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		base, stop := startBoard(t, h, "127.0.0.1")
		res, err := http.Get(base + id + "/proof?nonce=x")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusInternalServerError || !strings.Contains(string(b), "not a board token") || strings.Contains(string(b), h.home) {
			t.Fatalf("malformed token %q: %d %s", bad, res.StatusCode, b)
		}
		stop()
	}
}

func TestBoardWarnsOnANetworkAddress(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	if out := runBoard(t, h, "0.0.0.0:0"); !strings.Contains(out, "plain HTTP") {
		t.Fatalf("no warning for a network address: %q", out)
	}
	if out := runBoard(t, h); strings.Contains(out, "plain HTTP") {
		t.Fatalf("loopback board warns: %q", out)
	}
}

func TestOneBoardServesTwoFleets(t *testing.T) {
	t.Parallel()
	a := newHarness(t)
	a.ok("init", "--name", "alpha")
	b := newHarness(t)
	b.vars = a.vars
	b.ok("init", "--name", "beta")
	base, _ := startBoard(t, a, "127.0.0.1")
	urlA, tokenA := fleetPage(t, base, a)
	urlB, tokenB := fleetPage(t, base, b)
	if tokenA == tokenB {
		t.Fatal("two fleets share one token")
	}
	if code, body := login(t, urlA, tokenA); code != http.StatusOK || !strings.Contains(body, `"name":"alpha"`) {
		t.Fatalf("alpha = %d\n%s", code, body)
	}
	if code, body := login(t, urlB, tokenB); code != http.StatusOK || !strings.Contains(body, `"name":"beta"`) {
		t.Fatalf("beta = %d\n%s", code, body)
	}
	if code, _ := login(t, urlB, tokenA); code != http.StatusUnauthorized {
		t.Fatalf("beta with alpha's token = %d", code)
	}
	code, list := fleetList(t, base, hostCookie(urlA, tokenA), hostCookie(urlB, tokenB))
	if code != http.StatusOK || !strings.Contains(list, "alpha") || !strings.Contains(list, "beta") {
		t.Fatalf("fleet list = %d:\n%s", code, list)
	}
}

func TestTheRailListsOnlyFleetsTheBrowserHoldsALiveTokenFor(t *testing.T) {
	t.Parallel()
	a := newHarness(t)
	a.ok("init", "--name", "alpha")
	b := newHarness(t)
	b.vars = a.vars
	b.ok("init", "--name", "beta")
	c := newHarness(t)
	c.vars = a.vars
	c.ok("init", "--name", "gamma")
	base, _ := startBoard(t, a, "127.0.0.1")
	urlA, tokenA := fleetPage(t, base, a)
	urlB, tokenB := fleetPage(t, base, b)
	fleetPage(t, base, c)
	listed := func(cookies ...*http.Cookie) string {
		t.Helper()
		code, body := fleetList(t, base, cookies...)
		if code != http.StatusOK {
			t.Fatalf("fleets = %d:\n%s", code, body)
		}
		return body
	}
	if body := listed(hostCookie(urlA, tokenA)); !strings.Contains(body, `"name":"alpha"`) || strings.Contains(body, "beta") || strings.Contains(body, "gamma") {
		t.Fatalf("one login lists more than its fleet:\n%s", body)
	}
	body := listed(hostCookie(urlA, tokenA), hostCookie(urlB, tokenB))
	if !strings.Contains(body, `"name":"alpha"`) || !strings.Contains(body, `"name":"beta"`) || strings.Contains(body, "gamma") {
		t.Fatalf("two logins:\n%s", body)
	}
	path := filepath.Join(b.home, "board.token")
	if err := os.WriteFile(path, []byte(strings.Repeat("e", 48)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if body := listed(hostCookie(urlA, tokenA), hostCookie(urlB, tokenB)); strings.Contains(body, "beta") {
		t.Fatalf("a rotated token still lists its fleet:\n%s", body)
	}
}

func TestTheRealBoardListsItsFleetsAndFeaturesInTheAPI(t *testing.T) {
	t.Parallel()
	a := newHarness(t)
	a.ok("init", "--name", "alpha")
	b := newHarness(t)
	b.vars = a.vars
	b.ok("init", "--name", "beta")
	base, _ := startBoard(t, a, "127.0.0.1")
	urlA, tokenA := fleetPage(t, base, a)
	fleetPage(t, base, b)
	get := func(p string, cookies ...*http.Cookie) (int, string) {
		t.Helper()
		req, err := http.NewRequest("GET", base+p, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(out)
	}
	host := &http.Cookie{Name: "hand_board_" + path.Base(urlA), Value: tokenA}
	code, body := get("/api/v1/fleets", host)
	if code != http.StatusOK || !strings.Contains(body, `"name":"alpha"`) || !strings.Contains(body, `"pill"`) || strings.Contains(body, "unavailable") || strings.Contains(body, "beta") {
		t.Fatalf("fleets = %d:\n%s", code, body)
	}
	code, body = get("/api/v1/meta", host)
	if code != http.StatusOK || !strings.Contains(body, `"version":"`+cli.Version+`"`) || !strings.Contains(body, `"features":["account_fill","account_logins","account_sign_in","accounts","accounts_manage","alerts","answer_attachments","events","fleets","gc","history","host","links","mcp","pair","phone","runner_accounts","runner_sign_in","secrets","skills","skills_manage","skills_sync"]`) {
		t.Fatalf("meta = %d:\n%s", code, body)
	}
	machine := strings.TrimSpace(cli.HostName())
	if machine == "" || machine == cli.Version {
		t.Skipf("machine name %q cannot tell the host from the version", machine)
	}
	quoted, err := json.Marshal(machine)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, `"host":`+string(quoted)) {
		t.Fatalf("meta host is not %s:\n%s", quoted, body)
	}
	if code, _ := get("/api/v1/meta"); code != http.StatusUnauthorized {
		t.Fatalf("meta without a session = %d", code)
	}
}

func TestAMovedFleetIsFollowed(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("moving a home whose files are open is Unix-only")
	}
	h := initWithProject(t)
	base, _ := startBoard(t, h, "127.0.0.1")
	fleetURL, token := fleetPage(t, base, h)
	if code, _ := login(t, fleetURL, token); code != http.StatusOK {
		t.Fatalf("before the move = %d", code)
	}
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(h.home, moved); err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(fleetURL + "/api/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("a fleet whose home is gone = %d, want 404", res.StatusCode)
	}
	h.home = moved
	h.ok("init")
	if _, errOut, code := h.run("task", "add", "hand", "Filed after the move"); code != 3 || !strings.Contains(errOut, "the board is running") {
		t.Fatalf("task add beside a live board: code=%d stderr=%q", code, errOut)
	}
	if err := os.Remove(filepath.Join(h.vars["SECONDHAND_HOME"], "board.pid")); err != nil {
		t.Fatal(err)
	}
	h.ok("task", "add", "hand", "Filed after the move")
	fresh := strings.Repeat("c", 48)
	if err := os.WriteFile(filepath.Join(moved, "board.token"), []byte(fresh+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := login(t, fleetURL, token); code != http.StatusUnauthorized {
		t.Fatalf("the old home's token still works: %d", code)
	}
	if code, body := login(t, fleetURL, fresh); code != http.StatusOK || !strings.Contains(body, `"inbox":1`) {
		t.Fatalf("after the move = %d\n%s", code, body)
	}
}

func TestBoardAddrIsWrittenAndRemoved(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	base, stop := startBoard(t, h, "127.0.0.1")
	b, err := os.ReadFile(addrFile(h))
	if err != nil || !regexp.MustCompile(`^127\.0\.0\.1:[0-9]+\n$`).Match(b) || "http://"+strings.TrimSpace(string(b)) != base {
		t.Fatalf("board.addr = %q, %v", b, err)
	}
	req, err := http.NewRequest("GET", base+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "text/html")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("the recorded address answers %d", res.StatusCode)
	}
	stop()
	if _, err := os.Stat(addrFile(h)); !os.IsNotExist(err) {
		t.Fatalf("board.addr after stop: %v", err)
	}
	_, stop = startBoard(t, h, "127.0.0.1")
	if err := os.WriteFile(addrFile(h), []byte("127.0.0.1:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop()
	if b, err := os.ReadFile(addrFile(h)); err != nil || string(b) != "127.0.0.1:1\n" {
		t.Fatalf("another board's address was removed: %q, %v", b, err)
	}
}

func TestANetworkBoardRecordsALoopbackAddress(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	base, _ := startBoard(t, h, "0.0.0.0")
	if !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatalf("board.addr for 0.0.0.0 = %q", base)
	}
}

func TestARotatedTokenWorksWithoutARestart(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	base, _ := startBoard(t, h, "127.0.0.1")
	fleetURL, old := fleetPage(t, base, h)
	if code, _ := login(t, fleetURL, old); code != http.StatusOK {
		t.Fatalf("first token = %d", code)
	}
	path := filepath.Join(h.home, "board.token")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	fresh := strings.Repeat("d", 48)
	if err := os.WriteFile(path, []byte(fresh+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := login(t, fleetURL, fresh); code != http.StatusOK {
		t.Fatalf("rotated token = %d", code)
	}
	if code, _ := login(t, fleetURL, old); code != http.StatusUnauthorized {
		t.Fatalf("the old token still works: %d", code)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	remade, _ := fleetPage(t, base, h)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the board did not remake a deleted token: %v", err)
	}
	if code, _ := login(t, remade, strings.TrimSpace(string(b))); code != http.StatusOK {
		t.Fatalf("remade token = %d", code)
	}
}

func TestASecondBoardOnTheSameAddressLeavesTheFirstAlone(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	base, stop := startBoard(t, h, "127.0.0.1")
	if _, _, code := h.run("board", "--addr", strings.TrimPrefix(base, "http://")); code == 0 {
		t.Fatal("a second board bound the same address")
	}
	if b, err := os.ReadFile(addrFile(h)); err != nil || strings.TrimSpace(string(b)) != strings.TrimPrefix(base, "http://") {
		t.Fatalf("board.addr = %q, %v", b, err)
	}
	wantPID(t, filepath.Join(h.vars["SECONDHAND_HOME"], "board.pid"))
	if res, err := http.Get(base + "/"); err != nil {
		t.Fatalf("the first board stopped answering: %v", err)
	} else {
		_ = res.Body.Close()
	}
	stop()
}

type phoneData struct {
	Data struct {
		App *struct {
			Link   string `json:"link"`
			Fleets []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"fleets"`
		} `json:"app"`
		Iroh *struct {
			State string `json:"state"`
			Tone  string `json:"tone"`
			Text  string `json:"text"`
			ID    string `json:"id"`
		} `json:"iroh"`
		Devices []struct {
			Phone  string `json:"phone"`
			Name   string `json:"name"`
			Fleets []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"fleets"`
		} `json:"devices"`
	} `json:"data"`
}

func hostAPI(t *testing.T, method, fleetURL, route string, body any, csrf string, cookies []*http.Cookie) (*http.Response, phoneData, string) {
	t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, fleetURL+"/api/v1"+route, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		req.Header.Set("X-Hand-CSRF", csrf)
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var got phoneData
	_ = json.Unmarshal(raw, &got)
	return res, got, string(raw)
}

func TestTheBoardCachesItsHarnessLookupForFiveSeconds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bin := t.TempDir()
	h.vars["PATH"] = bin
	base, _ := startBoard(t, h, "127.0.0.1")
	fleetURL, token := fleetPage(t, base, h)
	page := func() string {
		t.Helper()
		req, err := http.NewRequest("GET", fleetURL+"/api/v1/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(hostCookie(fleetURL, token))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const missing = "codex not found on the board"
	if !strings.Contains(page(), missing) {
		t.Fatalf("codex was found before it was installed")
	}
	fakebin.Install(t, bin, "codex", "printer", map[string]string{"out": ""})
	if !strings.Contains(page(), missing) {
		t.Fatal("the board searched PATH again inside the cache window")
	}
	h.advance(6 * time.Second)
	if strings.Contains(page(), missing) {
		t.Fatal("the board kept the cached miss after the cache window")
	}
}
