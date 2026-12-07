package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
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
	res, err := http.Get(base + "/" + id + "/")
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
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := (&http.Client{Jar: jar}).Get(fleetURL + "/?token=" + token)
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
		res, err := http.Get(base + id + "/")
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
	if code, body := login(t, urlA, tokenA); code != http.StatusOK || !strings.Contains(body, `<h1 class="fleet-name" title="alpha">alpha</h1>`) {
		t.Fatalf("alpha = %d\n%s", code, body)
	}
	if code, body := login(t, urlB, tokenB); code != http.StatusOK || !strings.Contains(body, `<h1 class="fleet-name" title="beta">beta</h1>`) {
		t.Fatalf("beta = %d\n%s", code, body)
	}
	if code, _ := login(t, urlB, tokenA); code != http.StatusForbidden {
		t.Fatalf("beta with alpha's token = %d", code)
	}
	res, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	list, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if !strings.Contains(string(list), "alpha") || !strings.Contains(string(list), "beta") {
		t.Fatalf("fleet list:\n%s", list)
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
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	get := func(u string) string {
		t.Helper()
		res, err := (&http.Client{Jar: jar}).Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d %v", u, res.StatusCode, err)
		}
		return string(body)
	}
	label := func(name string) string { return `<span class="label">` + name + `</span>` }
	get(urlA + "/?token=" + tokenA)
	if body := get(urlA + "/"); !strings.Contains(body, label("alpha")) || strings.Contains(body, "beta") || strings.Contains(body, "gamma") {
		t.Fatalf("one login lists more than its fleet:\n%s", body)
	}
	get(urlB + "/?token=" + tokenB)
	body := get(urlA + "/")
	if !strings.Contains(body, label("alpha")) || !strings.Contains(body, label("beta")) || strings.Contains(body, "gamma") {
		t.Fatalf("two logins:\n%s", body)
	}
	path := filepath.Join(b.home, "board.token")
	if err := os.WriteFile(path, []byte(strings.Repeat("e", 48)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if body := get(urlA + "/"); strings.Contains(body, "beta") {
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
	if code != http.StatusOK || !strings.Contains(body, `"version":"`+cli.Version+`"`) || !strings.Contains(body, `"features":["alerts","events","fleets","history","host","links","mcp","pair","phone","skills","skills_manage","skills_sync"]`) {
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

func TestAPairedPhoneListsItsFleetsThroughTheRealBoard(t *testing.T) {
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
	proxied := map[string]string{"X-Forwarded-For": "100.64.0.7"}
	send := func(method, u string, form url.Values, cookies []*http.Cookie) (*http.Response, string) {
		t.Helper()
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequest(method, u, body)
		if err != nil {
			t.Fatal(err)
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for k, v := range proxied {
			req.Header.Set(k, v)
		}
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, string(out)
	}
	pair := func(fleetURL, token, id string) *http.Cookie {
		t.Helper()
		code, _, _, raw := hostCode(t, fleetURL, token, []*http.Cookie{{Name: "hand_board_" + id, Value: token}})
		if code == "" {
			t.Fatalf("no pairing code:\n%s", raw)
		}
		res, _ := send("POST", fleetURL+"/pair", url.Values{"code": {code}, "name": {"Pixel"}}, nil)
		for _, ck := range res.Cookies() {
			if ck.Name == "hand_phone_"+id {
				return ck
			}
		}
		t.Fatalf("pair = %d, no phone cookie", res.StatusCode)
		return nil
	}
	idA, idB := path.Base(urlA), path.Base(urlB)
	companion := []*http.Cookie{pair(urlA, tokenA, idA), pair(urlB, tokenB, idB)}
	_, home := send("GET", base+"/", nil, companion)
	if !strings.Contains(home, ">alpha</a>") || !strings.Contains(home, ">beta</a>") || strings.Contains(home, "gamma") {
		t.Fatalf("the phone's fleet list:\n%s", home)
	}
	if _, nobody := send("GET", base+"/", nil, nil); strings.Contains(nobody, "alpha") || strings.Contains(nobody, "beta") {
		t.Fatalf("a proxied request with no phone session sees fleets:\n%s", nobody)
	}
	res, page := send("GET", urlA+"/", nil, companion)
	if res.StatusCode != http.StatusOK || !strings.Contains(page, `<span class="label">beta</span>`) || strings.Contains(page, "gamma") {
		t.Fatalf("alpha's rail on the phone = %d:\n%s", res.StatusCode, page)
	}
}

func TestOneCodePairsAPhoneWithSeveralFleetsThroughTheRealBoard(t *testing.T) {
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
	urlC, _ := fleetPage(t, base, c)
	idA, idB, idC := path.Base(urlA), path.Base(urlB), path.Base(urlC)
	proxied := map[string]string{"X-Forwarded-For": "100.64.0.7"}
	send := func(method, u string, form url.Values, cookies []*http.Cookie) (*http.Response, string) {
		t.Helper()
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequest(method, u, body)
		if err != nil {
			t.Fatal(err)
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for k, v := range proxied {
			req.Header.Set(k, v)
		}
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, string(out)
	}
	host := []*http.Cookie{{Name: "hand_board_" + idA, Value: tokenA}, {Name: "hand_board_" + idB, Value: tokenB}}
	if code, _, res, raw := hostCode(t, urlA, tokenA, host, idC); code != "" || res.StatusCode != http.StatusForbidden {
		t.Fatalf("a fleet the host holds no token for = %d:\n%s", res.StatusCode, raw)
	}
	code, minted, _, raw := hostCode(t, urlA, tokenA, host, idB)
	if code == "" || len(minted.Data.Code.Fleets) != 2 || minted.Data.Code.Fleets[0].Name != "alpha" || minted.Data.Code.Fleets[1].Name != "beta" {
		t.Fatalf("no code for two fleets:\n%s", raw)
	}
	res, result := send("POST", urlA+"/pair", url.Values{"code": {code}, "name": {"Pixel"}}, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(result, "Paired with alpha and beta.") || strings.Contains(result, "gamma") {
		t.Fatalf("pair = %d:\n%s", res.StatusCode, result)
	}
	var companion []*http.Cookie
	for _, ck := range res.Cookies() {
		if ck.MaxAge > 0 {
			companion = append(companion, ck)
		}
	}
	if len(companion) != 2 {
		t.Fatalf("cookies = %v", companion)
	}
	for _, fleetURL := range []string{urlA, urlB} {
		res, page := send("GET", fleetURL+"/", nil, companion)
		if res.StatusCode != http.StatusOK || !strings.Contains(page, `href="/`+idA+`/"`) || !strings.Contains(page, `href="/`+idB+`/"`) || strings.Contains(page, "gamma") {
			t.Fatalf("%s on the phone = %d:\n%s", fleetURL, res.StatusCode, page)
		}
		if strings.Contains(page, tokenA) || strings.Contains(page, tokenB) {
			t.Fatalf("%s holds a fleet token", fleetURL)
		}
	}
	if res, _ := send("GET", urlC+"/", nil, companion); res.StatusCode != http.StatusForbidden {
		t.Fatalf("a fleet outside the code = %d", res.StatusCode)
	}
	if err := os.WriteFile(filepath.Join(b.home, "board.token"), []byte(strings.Repeat("d", 48)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, _ := send("GET", urlB+"/", nil, companion); res.StatusCode != http.StatusForbidden {
		t.Fatalf("beta after its token changed = %d", res.StatusCode)
	}
	if res, _ := send("GET", urlA+"/", nil, companion); res.StatusCode != http.StatusOK {
		t.Fatalf("alpha after beta's token changed = %d", res.StatusCode)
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
	res, err := http.Get(fleetURL + "/")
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
	if code, _ := login(t, fleetURL, token); code != http.StatusForbidden {
		t.Fatalf("the old home's token still works: %d", code)
	}
	if code, body := login(t, fleetURL, fresh); code != http.StatusOK || !strings.Contains(body, "Filed after the move") {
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
	res, err := http.Get(base + "/")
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

func postBoard(t *testing.T, base, token, path string, form url.Values) int {
	t.Helper()
	form.Set("csrf", token)
	req, err := http.NewRequest("POST", base+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "hand_board_" + base[strings.LastIndex(base, "/")+1:], Value: token})
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

func TestALoopbackBoardServesControls(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	base, stop := startBoard(t, h, "127.0.0.1")
	fleetURL, token := fleetPage(t, base, h)
	if code := postBoard(t, fleetURL, token, "/supervisor/send", url.Values{"text": {"hello from the board"}}); code != http.StatusSeeOther {
		t.Fatalf("send = %d", code)
	}
	if got := rt.prompts(); !slices.Equal(got, []string{"hello from the board"}) {
		t.Fatalf("prompts = %q", got)
	}
	if out := stop(); !strings.Contains(out, "Chat with the supervisor") {
		t.Fatalf("board out = %q", out)
	}
}

func TestANetworkBoardIsReadOnly(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	base, stop := startBoard(t, h, "0.0.0.0")
	fleetURL, token := fleetPage(t, base, h)
	if code := postBoard(t, fleetURL, token, "/supervisor/send", url.Values{"text": {"hello"}}); code != http.StatusForbidden {
		t.Fatalf("send on a network board = %d", code)
	}
	if got := rt.prompts(); len(got) != 0 {
		t.Fatalf("prompts = %q", got)
	}
	if out := stop(); !strings.Contains(out, "Supervisor controls are off on a network address; answering decisions and acknowledging reports still work") {
		t.Fatalf("board out = %q", out)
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
	if code, _ := login(t, fleetURL, old); code != http.StatusForbidden {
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
		Code *struct {
			Code   string `json:"code"`
			Fleets []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"fleets"`
		} `json:"code"`
		App *struct {
			Link string `json:"link"`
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

func hostCode(t *testing.T, fleetURL, token string, cookies []*http.Cookie, fleets ...string) (string, phoneData, *http.Response, string) {
	t.Helper()
	res, got, raw := hostAPI(t, "POST", fleetURL, "/phone/code", map[string]any{"base": "https://host.example", "fleets": fleets}, token, cookies)
	if got.Data.Code == nil {
		return "", got, res, raw
	}
	return got.Data.Code.Code, got, res, raw
}

func proxiedSend(t *testing.T, method, u string, form url.Values, cookies []*http.Cookie) (*http.Response, string) {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("X-Forwarded-For", "100.64.0.7")
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(out)
}

func TestARevokeEverywhereReachesEveryFleetThroughTheRealBoard(t *testing.T) {
	t.Parallel()
	a := newHarness(t)
	a.ok("init", "--name", "alpha")
	b := newHarness(t)
	b.vars = a.vars
	b.ok("init", "--name", "beta")
	c := newHarness(t)
	c.vars = a.vars
	c.ok("init", "--name", "gamma")
	d := newHarness(t)
	d.vars = a.vars
	d.ok("init", "--name", "delta")
	base, _ := startBoard(t, a, "127.0.0.1")
	urlA, tokenA := fleetPage(t, base, a)
	urlB, tokenB := fleetPage(t, base, b)
	urlC, tokenC := fleetPage(t, base, c)
	urlD, tokenD := fleetPage(t, base, d)
	idA, idB, idC, idD := path.Base(urlA), path.Base(urlB), path.Base(urlC), path.Base(urlD)
	login := func(id, token string) *http.Cookie { return &http.Cookie{Name: "hand_board_" + id, Value: token} }
	all := []*http.Cookie{login(idA, tokenA), login(idB, tokenB), login(idC, tokenC), login(idD, tokenD)}
	code, _, _, raw := hostCode(t, urlA, tokenA, all, idB, idC)
	if code == "" {
		t.Fatalf("no code:\n%s", raw)
	}
	res, result := proxiedSend(t, "POST", urlA+"/pair", url.Values{"code": {code}, "name": {"Pixel"}}, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(result, "Paired with alpha, beta and gamma.") {
		t.Fatalf("pair = %d:\n%s", res.StatusCode, result)
	}
	var companion []*http.Cookie
	for _, ck := range res.Cookies() {
		if ck.MaxAge > 0 {
			companion = append(companion, ck)
		}
	}
	if len(companion) != 3 {
		t.Fatalf("cookies = %v", companion)
	}
	opens := func(fleetURL string) int {
		res, _ := proxiedSend(t, "GET", fleetURL+"/", nil, companion)
		return res.StatusCode
	}
	_, list, raw := hostAPI(t, "GET", urlA, "/phone", nil, "", all[:3])
	if len(list.Data.Devices) != 1 || len(list.Data.Devices[0].Fleets) != 3 {
		t.Fatalf("the Companion list:\n%s", raw)
	}
	var held []string
	for _, f := range list.Data.Devices[0].Fleets {
		held = append(held, f.Name)
	}
	sort.Strings(held)
	if strings.Join(held, ",") != "alpha,beta,gamma" {
		t.Fatalf("the Companion list:\n%s", raw)
	}
	if strings.Contains(raw, "delta") {
		t.Fatalf("the Companion list names a fleet the phone is not in:\n%s", raw)
	}
	label := list.Data.Devices[0].Phone
	if res, _, _ := hostAPI(t, "POST", urlA, "/phone/revoke", map[string]any{"phone": label, "fleet": idB}, tokenA, all[:1]); res.StatusCode != http.StatusForbidden {
		t.Fatalf("a revoke in beta with no login for beta = %d", res.StatusCode)
	}
	if got := opens(urlB); got != http.StatusOK {
		t.Fatalf("beta after a refused revoke = %d", got)
	}
	if res, _, _ := hostAPI(t, "POST", urlA, "/phone/revoke", map[string]any{"phone": label, "fleet": idB}, tokenA, all[:2]); res.StatusCode != http.StatusOK {
		t.Fatalf("revoke in beta = %d", res.StatusCode)
	}
	if opens(urlB) != http.StatusForbidden || opens(urlA) != http.StatusOK || opens(urlC) != http.StatusOK {
		t.Fatalf("revoking in beta left alpha %d, beta %d, gamma %d", opens(urlA), opens(urlB), opens(urlC))
	}
	if res, _, _ := hostAPI(t, "POST", urlA, "/phone/revoke", map[string]any{"phone": label}, tokenA, []*http.Cookie{all[0], all[2]}); res.StatusCode != http.StatusOK {
		t.Fatalf("revoke everywhere = %d", res.StatusCode)
	}
	for name, fleetURL := range map[string]string{"alpha": urlA, "beta": urlB, "gamma": urlC} {
		if got := opens(fleetURL); got != http.StatusForbidden {
			t.Fatalf("a revoked phone opens %s = %d", name, got)
		}
	}
	if _, after, raw := hostAPI(t, "GET", urlA, "/phone", nil, "", all[:3]); len(after.Data.Devices) != 0 {
		t.Fatalf("the Companion list after a revoke everywhere:\n%s", raw)
	}
}

func TestTheBoardCachesItsHarnessLookupForFiveSeconds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bin := t.TempDir()
	h.vars["PATH"] = bin
	base, _ := startBoard(t, h, "127.0.0.1")
	fleetURL, token := fleetPage(t, base, h)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	page := func() string {
		t.Helper()
		res, err := client.Get(fleetURL + "/?token=" + token)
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
	const missing = "codex not found on the board&#39;s PATH"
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

func TestTheHarnessTurnsTheWebPagesOn(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	env := h.env(io.Discard, io.Discard)
	if env.Getenv("HAND_WEB") != "1" || !slices.Contains(env.Environ(), "HAND_WEB=1") {
		t.Fatalf("a harness board does not see HAND_WEB=1: %q %v", env.Getenv("HAND_WEB"), env.Environ())
	}
}
