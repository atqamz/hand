package desktop_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
)

const testToken = "0123456789abcdef0123456789abcdef0123456789abcdef"

func goldenServer(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	files := map[string]string{
		"/api/v1/status":       "status",
		"/api/v1/timeline":     "timeline",
		"/api/v1/tasks":        "tasks",
		"/api/v1/tasks/search": "tasks-search",
		"/api/v1/projects":     "projects",
		"/api/v1/task/t1":      "task",
		"/api/v1/attempt/a1":   "attempt-running",
		"/api/v1/decision/d1":  "decision",
		"/api/v1/report/r1":    "report",
		"/api/v1/models":       "models",
	}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		prefix := "/" + fleetID
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		if rest == "/proof" {
			if _, err := r.Cookie("hand_board_" + fleetID); err == nil {
				t.Error("the proof request carried the token")
			}
			mac := hmac.New(sha256.New, []byte(testToken))
			mac.Write([]byte(r.URL.Query().Get("nonce")))
			io.WriteString(w, hex.EncodeToString(mac.Sum(nil)))
			return
		}
		name, ok := files[rest]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"status":404,"code":"not_found","message":"not found"}}`)
			return
		}
		c, err := r.Cookie("hand_board_" + fleetID)
		if err != nil || c.Value != testToken {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"status":401,"code":"unauthorized","message":"this request needs the board's session cookie"}}`)
			return
		}
		b, err := os.ReadFile(filepath.Join("..", "board", "testdata", "api", name+".json"))
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return srv, &paths
}

type deadlineRecorder map[string]time.Duration

func (d deadlineRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	if at, ok := r.Context().Deadline(); ok {
		d[r.URL.Path] = time.Until(at)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (d deadlineRecorder) atLeast(t *testing.T, wait time.Duration, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if got := d["/"+fleetID+"/api/v1"+path]; got < wait {
			t.Fatalf("the client gives %s %v, want at least %v", path, got, wait)
		}
	}
}

func goldenClient(t *testing.T, base string) *desktop.HTTPClient {
	t.Helper()
	return &desktop.HTTPClient{
		Base:  base,
		Known: []desktop.Fleet{{ID: fleetID, Name: "golden"}},
		Token: func(fleet string) (string, error) {
			if fleet != fleetID {
				return "", errors.New("no token")
			}
			return testToken, nil
		},
		HTTP: http.DefaultClient,
	}
}

func TestHTTPClientReadsTheGoldenAPI(t *testing.T) {
	srv, paths := goldenServer(t)
	c := goldenClient(t, srv.URL)
	ctx := context.Background()

	if fleets := c.Fleets(); len(fleets) != 1 || fleets[0].ID != fleetID {
		t.Fatalf("fleets = %+v", fleets)
	}
	if name, err := c.Name(ctx, fleetID); err != nil || name != "golden" {
		t.Fatalf("name = %q, %v", name, err)
	}
	st, err := c.Status(ctx, fleetID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Pill != "working" || st.Needs.Waiting != 4 || len(st.Needs.Items) != 4 || st.Needs.Items[0].Word != "FAILED" {
		t.Fatalf("status = %+v", st)
	}
	if st.Supervisor == nil || st.Supervisor.Ref != "s1" || !st.Supervisor.Live {
		t.Fatalf("supervisor = %+v", st.Supervisor)
	}
	tl, err := c.Timeline(ctx, fleetID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tl.Entries) != 3 || tl.Working == nil || tl.Working.Ref != "s1" || tl.Entries[0].Text != "All good." {
		t.Fatalf("timeline = %+v", tl)
	}
	ts, err := c.Tasks(ctx, fleetID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(ts.Groups) != 2 || ts.Groups[0].Name != "Active" || ts.Groups[0].Tasks[0].Ref != "t1" {
		t.Fatalf("tasks = %+v", ts)
	}
	se, err := c.TaskSearch(ctx, fleetID, desktop.TaskSearchQuery{Q: "the", Status: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if se.Total != 6 || se.Pages != 1 || se.PageSize != 50 || se.Groups[0].Name != "Sun 1 Nov UTC" ||
		se.Groups[0].Tasks[0].Ref != "t6" || se.Groups[0].Tasks[0].UpdatedAt == "" {
		t.Fatalf("search = %+v", se)
	}
	pr, err := c.Projects(ctx, fleetID)
	if err != nil || len(pr.Projects) != 1 || pr.Projects[0] != "hand" {
		t.Fatalf("projects = %+v, %v", pr, err)
	}
	td, err := c.Task(ctx, fleetID, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(td.Attempts) != 1 || td.Attempts[0].State != "running" {
		t.Fatalf("task = %+v", td)
	}
	ad, err := c.Attempt(ctx, fleetID, "a1")
	if err != nil {
		t.Fatal(err)
	}
	if ad.Brief != "x" || ad.Duration != "20m" || len(ad.Reports) != 1 {
		t.Fatalf("attempt = %+v", ad)
	}
	dd, err := c.Decision(ctx, fleetID, "d1")
	if err != nil {
		t.Fatal(err)
	}
	if len(dd.Options) != 2 || dd.Options[1].Label != "No, rename it" || !strings.Contains(dd.Body, "Yes, keep it") {
		t.Fatalf("decision = %+v", dd)
	}
	rd, err := c.Report(ctx, fleetID, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rd.Report.Body, "All tests pass.") || rd.Task.Ref != "t1" {
		t.Fatalf("report = %+v", rd)
	}
	for i, p := range *paths {
		if strings.Contains(p, testToken) {
			t.Fatalf("the token is in the URL: %s", p)
		}
		if strings.Contains(p, "/api/v1/") && (i == 0 || !strings.Contains((*paths)[i-1], "/proof?")) {
			t.Fatalf("an API read went before its proof: %v", *paths)
		}
	}
}

func TestHTTPClientSearchesWithTheQueryAndNeverWithTheCursor(t *testing.T) {
	srv, paths := goldenServer(t)
	c := goldenClient(t, srv.URL)
	ctx := context.Background()
	q := desktop.TaskSearchQuery{Q: "fix login", Status: "done", Project: "web", Since: "2026-10-01", Until: "2026-10-31", Page: 2}
	if _, err := c.TaskSearch(ctx, fleetID, q); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TaskSearch(ctx, fleetID, q); err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, p := range *paths {
		if strings.Contains(p, "/tasks/search") {
			seen = append(seen, p)
		}
	}
	if len(seen) != 2 || seen[0] != seen[1] {
		t.Fatalf("searches = %q", seen)
	}
	for _, want := range []string{"q=fix+login", "status=done", "project=web", "since=2026-10-01", "until=2026-10-31", "page=2"} {
		if !strings.Contains(seen[0], want) {
			t.Errorf("search URL %q lacks %q", seen[0], want)
		}
	}
	if strings.Contains(seen[0], "since="+url.QueryEscape("ZjA")) {
		t.Errorf("the search sent a cursor as since: %q", seen[0])
	}
}

func TestHTTPClientReportsTheAPIsErrors(t *testing.T) {
	srv, _ := goldenServer(t)
	c := goldenClient(t, srv.URL)
	ctx := context.Background()

	_, err := c.Task(ctx, fleetID, "t999")
	var api *desktop.APIError
	if !errors.As(err, &api) || api.Status != 404 || api.Code != "not_found" {
		t.Fatalf("error = %v", err)
	}
	if _, err := c.Status(ctx, "not-a-fleet"); err == nil {
		t.Fatal("a malformed fleet id was accepted")
	}
	c.Token = func(string) (string, error) { return "", errors.New("no board.token yet") }
	if _, err := c.Status(ctx, fleetID); err == nil || !strings.Contains(err.Error(), "board.token") {
		t.Fatalf("error = %v", err)
	}
}

func TestHTTPClientRejectsAnotherContract(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"version", `{"version":2,"fleet":{"id":"` + fleetID + `","name":"x"},"data":{}}`},
		{"fleet", `{"version":1,"fleet":{"id":"f00000000e0ab","name":"x"},"data":{}}`},
		{"not json", `not an envelope`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/proof") {
					proof(w, r)
					return
				}
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := goldenClient(t, srv.URL)
			if _, err := c.Status(context.Background(), fleetID); err == nil {
				t.Fatal("the client accepted another contract")
			}
		})
	}
}

func TestHTTPClientReportsATransportError(t *testing.T) {
	srv, _ := goldenServer(t)
	c := goldenClient(t, srv.URL)
	srv.Close()
	_, err := c.Status(context.Background(), fleetID)
	if err == nil || !strings.Contains(err.Error(), "answers at") {
		t.Fatalf("error = %v", err)
	}
}

func proof(w http.ResponseWriter, r *http.Request) {
	mac := hmac.New(sha256.New, []byte(testToken))
	mac.Write([]byte(r.URL.Query().Get("nonce")))
	io.WriteString(w, hex.EncodeToString(mac.Sum(nil)))
}

func TestTheClientWithholdsTheTokenFromAnotherService(t *testing.T) {
	var cookies int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("hand_board_" + fleetID); err == nil {
			cookies++
		}
		io.WriteString(w, "not a proof")
	}))
	defer srv.Close()
	c := goldenClient(t, srv.URL)
	_, err := c.Status(context.Background(), fleetID)
	if err == nil || !strings.Contains(err.Error(), "no board for fleet") || !strings.Contains(err.Error(), "hand board start") || strings.Contains(err.Error(), "hand open") {
		t.Fatalf("error = %v", err)
	}
	if cookies != 0 {
		t.Fatalf("the token went to a service that could not prove it is the board")
	}
}

func TestTheProofRequestDoesNotUseTheCookieJar(t *testing.T) {
	srv, _ := goldenServer(t)
	c := goldenClient(t, srv.URL)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(u, []*http.Cookie{{Name: "hand_board_" + fleetID, Value: testToken}})
	c.HTTP = &http.Client{Jar: jar}
	if _, err := c.Status(context.Background(), fleetID); err != nil {
		t.Fatal(err)
	}
}

func TestTheClientRefusesAProofRedirect(t *testing.T) {
	var cookies int
	board := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("hand_board_" + fleetID); err == nil {
			cookies++
		}
		if strings.HasSuffix(r.URL.Path, "/proof") {
			proof(w, r)
		}
	}))
	defer board.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("hand_board_" + fleetID); err == nil {
			cookies++
		}
		http.Redirect(w, r, board.URL+r.URL.Path+"?"+r.URL.RawQuery, http.StatusFound)
	}))
	defer srv.Close()
	c := goldenClient(t, srv.URL)
	_, err := c.Status(context.Background(), fleetID)
	if err == nil || !strings.Contains(err.Error(), "no board for fleet") || !strings.Contains(err.Error(), "hand board start") || strings.Contains(err.Error(), "hand open") {
		t.Fatalf("error = %v", err)
	}
	if cookies != 0 {
		t.Fatalf("the token went to a redirect target or the service at the recorded port")
	}
}

func TestTheClientRefusesAnAPIRedirect(t *testing.T) {
	var cookies int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("hand_board_" + fleetID); err == nil {
			cookies++
		}
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/proof") {
			proof(w, r)
			return
		}
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer srv.Close()
	c := goldenClient(t, srv.URL)
	if _, err := c.Status(context.Background(), fleetID); err == nil {
		t.Fatal("the client followed the API redirect")
	}
	if cookies != 0 {
		t.Fatalf("the token followed an API redirect")
	}
}

func TestHTTPClientReportsARejectedSession(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/proof") {
			proof(w, r)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"status":401,"code":"unauthorized","message":"this request needs the board's session cookie"}}`)
	}))
	defer srv.Close()
	c := goldenClient(t, srv.URL)
	_, err := c.Status(context.Background(), fleetID)
	var api *desktop.APIError
	if !errors.As(err, &api) || api.Code != "unauthorized" {
		t.Fatalf("error = %v", err)
	}
}

func writeLocal(t *testing.T, root string) (string, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "a-fleet")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "index"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "hand.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "board.token"), []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index", fleetID), []byte(home+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "board.addr"), []byte("127.0.0.1:7777\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, fleetID
}

func TestNewLocalFindsTheBoardAndTokens(t *testing.T) {
	root := t.TempDir()
	home, _ := writeLocal(t, root)
	c, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Base != "http://127.0.0.1:7777" {
		t.Fatalf("base = %q", c.Base)
	}
	fleets := c.Fleets()
	if len(fleets) != 1 || fleets[0].ID != fleetID || fleets[0].Name != fleetID || fleets[0].Home != home {
		t.Fatalf("fleets = %+v", fleets)
	}
	token, err := c.Token(fleetID)
	if err != nil || token != testToken {
		t.Fatalf("token = %q, %v", token, err)
	}
}

func TestNewLocalListsAFleetWithoutAToken(t *testing.T) {
	root := t.TempDir()
	home, _ := writeLocal(t, root)
	if err := os.Remove(filepath.Join(home, "board.token")); err != nil {
		t.Fatal(err)
	}
	c, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	fleets := c.Fleets()
	if len(fleets) != 1 || fleets[0].ID != fleetID {
		t.Fatalf("fleets = %+v", fleets)
	}
	if _, err := c.Token(fleetID); err == nil || !strings.Contains(err.Error(), "hand board start") || strings.Contains(err.Error(), "hand open") {
		t.Fatalf("token error = %v", err)
	}
	if _, err := c.Token("f000000000000"); err == nil || !strings.Contains(err.Error(), "hand board start") || strings.Contains(err.Error(), "hand open") {
		t.Fatalf("unknown fleet token error = %v", err)
	}
}

func TestAFleetWhoseNameLookupFailedIsNamedByTheNextStatusRead(t *testing.T) {
	golden, _ := goldenServer(t)
	var reads atomic.Int32
	late := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/status") && reads.Add(1) == 1 {
			http.Error(w, "late", http.StatusServiceUnavailable)
			return
		}
		golden.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(late.Close)
	c := goldenClient(t, late.URL)
	c.Known[0].Name = ""
	a := desktop.New(func() (desktop.ReadModel, error) { return c, nil })
	posted := make(chan func(), 64)
	a.Post = func(fn func()) { posted <- fn }
	checked := make(chan []desktop.Fleet, 1)
	a.NewFleet = func(_ context.Context, req desktop.NewFleetRequest) (desktop.NewFleetResult, error) {
		checked <- req.Fleets
		return desktop.NewFleetResult{}, errors.New("stopped")
	}
	a.Boot()
	pump(t, posted, func() bool { return len(a.Fleets) > 0 })
	tt := newTester(a)
	click(t, tt, "New fleet")
	tt.Frame()
	click(t, tt, "Create fleet")
	held := <-checked
	pump(t, posted, func() bool { return a.Fleet.Name != "" })
	if a.Fleet.Name != "golden" || a.Fleets[0].Name != "golden" {
		t.Fatalf("fleet = %q, rail = %q after %d status reads", a.Fleet.Name, a.Fleets[0].Name, reads.Load())
	}
	if held[0].Name != "" {
		t.Fatalf("the New fleet check shares the list the window renames: %q", held[0].Name)
	}
}

func TestATokenlessFleetIsNamedInTheError(t *testing.T) {
	root := t.TempDir()
	home, _ := writeLocal(t, root)
	if err := os.Remove(filepath.Join(home, "board.token")); err != nil {
		t.Fatal(err)
	}
	c, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	app := newDesktop(func() (desktop.ReadModel, error) { return c, nil })
	app.Boot()
	tt := newTester(app)
	mustText(t, tt, "fleet "+fleetID+": no board.token", "hand board start")
	mustNotText(t, tt, "hand open")
	mustNotText(t, tt, "no fleets are registered")
}

func TestARunningBoardIsAskedForTheTokenItHasNotWrittenYet(t *testing.T) {
	root := t.TempDir()
	home, _ := writeLocal(t, root)
	token := filepath.Join(home, "board.token")
	if err := os.Remove(token); err != nil {
		t.Fatal(err)
	}
	inner, _ := linksBoard(t)
	board := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/"+fleetID+"/proof" {
			if err := os.WriteFile(token, []byte(testToken+"\n"), 0o600); err != nil {
				t.Error(err)
			}
		}
		inner.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(board.Close)
	if err := os.WriteFile(filepath.Join(root, "board.addr"), []byte(strings.TrimPrefix(board.URL, "http://")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Links(context.Background(), fleetID, []string{"reports/a.md"}); err != nil {
		t.Fatalf("a running board that had not written the token: %v", err)
	}
}

func TestATokenCreatedAfterLaunchIsRead(t *testing.T) {
	root := t.TempDir()
	home, _ := writeLocal(t, root)
	token := filepath.Join(home, "board.token")
	if err := os.Remove(token); err != nil {
		t.Fatal(err)
	}
	c, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Token(fleetID); err == nil || !strings.Contains(err.Error(), "no board.token yet") {
		t.Fatalf("token error = %v", err)
	}
	if err := os.WriteFile(token, []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := c.Token(fleetID)
	if err != nil || got != testToken {
		t.Fatalf("token = %q, %v after hand open wrote it", got, err)
	}
}

func TestALocalTokenMustBeAToken(t *testing.T) {
	root := t.TempDir()
	home, _ := writeLocal(t, root)
	if err := os.WriteFile(filepath.Join(home, "board.token"), []byte("short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Token(fleetID); err == nil || !strings.Contains(err.Error(), "not a board token") {
		t.Fatalf("error = %v", err)
	}
}

func TestAnUnreadableTokenStaysListedWithTheFix(t *testing.T) {
	root := t.TempDir()
	home, _ := writeLocal(t, root)
	token := filepath.Join(home, "board.token")
	if err := os.Remove(token); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(token, 0o700); err != nil {
		t.Fatal(err)
	}
	c, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if fleets := c.Fleets(); len(fleets) != 1 || fleets[0].ID != fleetID {
		t.Fatalf("fleets = %+v", fleets)
	}
	if _, err := c.Token(fleetID); err == nil ||
		!strings.Contains(err.Error(), "board.token cannot be read") || !strings.Contains(err.Error(), "delete it, then start the board") ||
		!strings.Contains(err.Error(), "hand board start") || strings.Contains(err.Error(), "hand open") {
		t.Fatalf("token error = %v", err)
	}
}

func TestNewLocalWithoutABoard(t *testing.T) {
	root := t.TempDir()
	if _, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	}); !errors.Is(err, desktop.ErrNoBoard) {
		t.Fatalf("error = %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("the root is unreadable: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("the desktop wrote %v into its root", entries)
	}
}

func TestNewLocalRefusesANetworkBoard(t *testing.T) {
	root := t.TempDir()
	writeLocal(t, root)
	if err := os.WriteFile(filepath.Join(root, "board.addr"), []byte("192.168.1.5:7777\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("error = %v", err)
	}
}

func TestNewLocalUsesHOME(t *testing.T) {
	home := t.TempDir()
	writeLocal(t, filepath.Join(home, ".secondhand"))
	c, err := desktop.NewLocal(func(key string) string {
		if key == "HOME" {
			return home
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Fleets()) != 1 {
		t.Fatalf("fleets = %+v", c.Fleets())
	}
}

func TestLocalRootFallsBackToUSERPROFILEOnWindowsOnly(t *testing.T) {
	home := t.TempDir()
	getenv := func(key string) string {
		if key == "USERPROFILE" {
			return home
		}
		return ""
	}
	got, err := desktop.LocalRoot(getenv, "windows")
	if want := filepath.Join(home, ".secondhand"); err != nil || got != want {
		t.Fatalf("windows: root = %q, %v, want %q", got, err, want)
	}
	if got, err := desktop.LocalRoot(getenv, "linux"); err == nil {
		t.Fatalf("linux: root = %q, want an error", got)
	}
}

type mutations struct {
	mu       sync.Mutex
	badCSRF  bool
	accepted bool
	// controlAccepted answers a supervisor control with the accepted envelope
	// the board sends when it ran the action but could not read the status.
	controlAccepted bool
	unread          bool
	warn            string
	body            string
	csrf            []string
	paths           []string
}

func mutationServer(t *testing.T) (*httptest.Server, *mutations) {
	t.Helper()
	m := &mutations{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/" + fleetID
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		if rest == "/proof" {
			proof(w, r)
			return
		}
		c, err := r.Cookie("hand_board_" + fleetID)
		if err != nil || c.Value != testToken {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"status":401,"code":"unauthorized","message":"this request needs the board's session cookie"}}`)
			return
		}
		if rest == "/api/v1/session" {
			csrf := testToken
			m.mu.Lock()
			if m.badCSRF {
				csrf = "wrong"
			}
			m.mu.Unlock()
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`","name":"golden"},"cursor":"c","generated_at":"2026-11-01T05:00:00Z","data":{"csrf":"`+csrf+`"}}`)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		m.mu.Lock()
		m.csrf = append(m.csrf, r.Header.Get("X-Hand-CSRF"))
		m.paths = append(m.paths, r.Method+" "+rest)
		m.mu.Unlock()
		if r.Header.Get("X-Hand-CSRF") != testToken {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":{"status":403,"code":"csrf_required","message":"the X-Hand-CSRF header is missing or wrong"}}`)
			return
		}
		var name string
		switch rest {
		case "/api/v1/decision/d1/answer":
			name = "decision-answered"
		case "/api/v1/report/r1/ack":
			name = "report-acked"
		case "/api/v1/message":
			name = "message-sent"
		case "/api/v1/supervisor/start", "/api/v1/supervisor/resume":
			name = "supervisor-started"
		case "/api/v1/supervisor/keys":
			name = "supervisor-keys"
		case "/api/v1/supervisor/stop", "/api/v1/supervisor/interrupt", "/api/v1/supervisor/force":
			name = "status"
		case "/api/v1/supervisor/switch":
			name = "supervisor-switched"
		case "/api/v1/models/refresh":
			name = "models-refreshed"
		case "/api/v1/attempt/a1/keys", "/api/v1/attempt/a1/clean":
			name = "attempt-running"
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"status":404,"code":"not_found","message":"not found"}}`)
			return
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		m.mu.Lock()
		m.body = string(b)
		accepted, control, unread, warn := m.accepted, m.controlAccepted, m.unread, m.warn
		m.mu.Unlock()
		if (name == "message-sent" && accepted) || (name == "status" && control) ||
			((name == "decision-answered" || name == "report-acked" || name == "attempt-running") && unread) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`","name":"golden"},"cursor":"c","generated_at":"2026-11-01T05:00:00Z","warn":"`+warn+`","data":{"accepted":true}}`)
			return
		}
		data, err := os.ReadFile(filepath.Join("..", "board", "testdata", "api", name+".json"))
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv, m
}

func TestHTTPClientAnswersAndAcks(t *testing.T) {
	srv, m := mutationServer(t)
	c := goldenClient(t, srv.URL)
	ctx := context.Background()

	dd, err := c.AnswerDecision(ctx, fleetID, "d1", "1. Yes, keep it", nil, "keep the docs", []string{"20261101-050000-1-shot.png"})
	if err != nil {
		t.Fatal(err)
	}
	if dd.Decision.Status != "answered" || !strings.Contains(dd.Decision.Answer, "keep the docs") {
		t.Fatalf("decision = %+v", dd.Decision)
	}
	m.mu.Lock()
	body, csrf := m.body, append([]string(nil), m.csrf...)
	m.mu.Unlock()
	if !strings.Contains(body, `"choice":"1. Yes, keep it"`) || !strings.Contains(body, `"note":"keep the docs"`) || !strings.Contains(body, `"attachments":["20261101-050000-1-shot.png"]`) {
		t.Fatalf("request body = %q", body)
	}
	if len(csrf) != 1 || csrf[0] != testToken {
		t.Fatalf("CSRF headers = %v", csrf)
	}

	rd, err := c.AckReport(ctx, fleetID, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if rd.Report.AckedBy != "operator (desktop)" || rd.Report.AckedAt == "" {
		t.Fatalf("report = %+v", rd.Report)
	}
}

func TestHTTPClientSendsSeveralChoicesForAMultiDecision(t *testing.T) {
	srv, m := mutationServer(t)
	c := goldenClient(t, srv.URL)
	_, err := c.AnswerDecision(context.Background(), fleetID, "d1", "", []string{"1. Yes, keep it", "2. No, rename it"}, "keep both", nil)
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	body := m.body
	m.mu.Unlock()
	if !strings.Contains(body, `"choices":["1. Yes, keep it","2. No, rename it"]`) || !strings.Contains(body, `"note":"keep both"`) {
		t.Fatalf("request body = %q", body)
	}
}

func TestHTTPClientReadsTheBoardsReceipts(t *testing.T) {
	srv, _ := mutationServer(t)
	c := goldenClient(t, srv.URL)
	ctx := context.Background()
	ans, err := c.AnswerDecision(ctx, fleetID, "d1", "1. Yes, keep it", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ans.Receipt != "d1 answered · s1 reads it now" {
		t.Fatalf("answer receipt = %q", ans.Receipt)
	}
	ack, err := c.AckReport(ctx, fleetID, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if ack.Receipt != "r1 marked read" {
		t.Fatalf("ack receipt = %q", ack.Receipt)
	}
	keys, err := c.PressKeys(ctx, fleetID, []string{"down", "enter"}, 6, screenDigest, 2, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if keys.Receipt != "Sent down enter to s1" {
		t.Fatalf("keys receipt = %q", keys.Receipt)
	}
	start, err := c.Supervise(ctx, fleetID, "start", "")
	if err != nil {
		t.Fatal(err)
	}
	if start.Receipt != "Starting the supervisor…" {
		t.Fatalf("start receipt = %q", start.Receipt)
	}
	if pressed, err := c.PressAttemptKeys(ctx, fleetID, "a1", "enter", 9, 4, screenDigest); err != nil || pressed.Receipt != "" {
		t.Fatalf("attempt keys receipt = %q, %v", pressed.Receipt, err)
	}
}

func TestHTTPClientSendsAMessage(t *testing.T) {
	srv, m := mutationServer(t)
	c := goldenClient(t, srv.URL)
	sent, err := c.SendMessage(context.Background(), fleetID, "hello from the desktop", nil)
	if err != nil {
		t.Fatal(err)
	}
	tl := sent.Timeline
	if !sent.Fresh || len(tl.Entries) == 0 || tl.Entries[0].Role != "operator" || tl.Entries[0].Text != "hello from the desktop" || !tl.Entries[0].Queued {
		t.Fatalf("sent = %+v", sent)
	}
	m.mu.Lock()
	body, csrf := m.body, append([]string(nil), m.csrf...)
	m.mu.Unlock()
	if !strings.Contains(body, `"text":"hello from the desktop"`) {
		t.Fatalf("request body = %q", body)
	}
	if len(csrf) != 1 || csrf[0] != testToken {
		t.Fatalf("CSRF headers = %v", csrf)
	}
}

func TestHTTPClientReportsAnAcceptedMessageWithoutATimeline(t *testing.T) {
	srv, m := mutationServer(t)
	m.mu.Lock()
	m.accepted = true
	m.mu.Unlock()
	c := goldenClient(t, srv.URL)
	sent, err := c.SendMessage(context.Background(), fleetID, "hello from the desktop", nil)
	if err != nil {
		t.Fatal(err)
	}
	if sent.Fresh || len(sent.Timeline.Entries) != 0 {
		t.Fatalf("sent = %+v", sent)
	}
	m.mu.Lock()
	body := m.body
	m.mu.Unlock()
	if !strings.Contains(body, `"text":"hello from the desktop"`) {
		t.Fatalf("request body = %q", body)
	}
}

func TestHTTPClientPostsSupervisorControls(t *testing.T) {
	srv, m := mutationServer(t)
	c := goldenClient(t, srv.URL)
	waits := deadlineRecorder{}
	c.HTTP = &http.Client{Timeout: 10 * time.Second, Transport: waits}
	ctx := context.Background()
	ctl, err := c.Supervise(ctx, fleetID, "stop", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if ctl.Stale || ctl.Status.Supervisor == nil || ctl.Status.Supervisor.Ref != "s1" {
		t.Fatalf("control = %+v", ctl)
	}
	digest := "0123456789abcdef0123456789abcdef"
	ctl, err = c.PressKeys(ctx, fleetID, []string{"down", "enter"}, 6, digest, 2, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if ctl.Stale || ctl.Status.Supervisor == nil {
		t.Fatalf("control = %+v", ctl)
	}
	waits.atLeast(t, time.Minute, "/supervisor/stop", "/supervisor/keys")
	m.mu.Lock()
	body, csrf, paths := m.body, append([]string(nil), m.csrf...), append([]string(nil), m.paths...)
	m.mu.Unlock()
	if len(paths) != 2 || paths[0] != "POST /api/v1/supervisor/stop" || paths[1] != "POST /api/v1/supervisor/keys" {
		t.Fatalf("requests = %v", paths)
	}
	if len(csrf) != 2 || csrf[0] != testToken || csrf[1] != testToken {
		t.Fatalf("CSRF headers = %v", csrf)
	}
	if !strings.Contains(body, `"keys":["down","enter"]`) || !strings.Contains(body, `"revision":6`) ||
		!strings.Contains(body, `"digest":"`+digest+`"`) || !strings.Contains(body, `"after":2`) || !strings.Contains(body, `"ref":"s1"`) {
		t.Fatalf("keys body = %q", body)
	}
	if _, err := c.Supervise(ctx, fleetID, "nope", ""); err == nil {
		t.Fatal("an unknown control was sent")
	}
	if _, err := c.Supervise(ctx, fleetID, "stop", ""); err == nil {
		t.Fatal("stop without the displayed supervisor was sent")
	}
}

func TestHTTPClientReadsTheModelList(t *testing.T) {
	srv, _ := goldenServer(t)
	c := goldenClient(t, srv.URL)
	ms, err := c.Models(context.Background(), fleetID)
	if err != nil {
		t.Fatal(err)
	}
	if ms.Current != "claude" || ms.Model != "sonnet" || ms.Effort != "low" || !ms.Switchable {
		t.Fatalf("models = %+v", ms)
	}
	if len(ms.Harnesses) != 6 || ms.Harnesses[0].Name != "claude" || len(ms.Harnesses[0].Groups[0].Models) != 4 {
		t.Fatalf("harnesses = %+v", ms.Harnesses)
	}
	if ms.Harnesses[1].Name != "codex" || len(ms.Harnesses[1].Groups) != 0 {
		t.Fatalf("codex = %+v", ms.Harnesses[1])
	}
	if ms.Harnesses[5].Name != "commandcode" {
		t.Fatalf("commandcode = %+v", ms.Harnesses[5])
	}
}

func TestHTTPClientStartsWithAChoiceSwitchesAndRefreshes(t *testing.T) {
	srv, m := mutationServer(t)
	c := goldenClient(t, srv.URL)
	waits := deadlineRecorder{}
	c.HTTP = &http.Client{Timeout: 10 * time.Second, Transport: waits}
	ctx := context.Background()

	start, err := c.StartWith(ctx, fleetID, "claude", "opus", "high", "")
	if err != nil {
		t.Fatal(err)
	}
	if start.Receipt != "Starting the supervisor…" || start.Status.Supervisor == nil {
		t.Fatalf("start = %+v", start)
	}
	m.mu.Lock()
	body := m.body
	m.mu.Unlock()
	if !strings.Contains(body, `"harness":"claude"`) || !strings.Contains(body, `"model":"opus"`) || !strings.Contains(body, `"effort":"high"`) || strings.Contains(body, `"account"`) {
		t.Fatalf("start body = %q", body)
	}
	if _, err := c.StartWith(ctx, fleetID, "claude", "opus", "high", "work"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	body = m.body
	m.mu.Unlock()
	if !strings.Contains(body, `"account":"work"`) {
		t.Fatalf("start with an account sent %q", body)
	}

	sw, err := c.Switch(ctx, fleetID, desktop.Switch{Ref: "s1", Model: "opus", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if sw.Receipt != "Switch applied" {
		t.Fatalf("switch receipt = %q", sw.Receipt)
	}
	m.mu.Lock()
	body = m.body
	m.mu.Unlock()
	if !strings.Contains(body, `"ref":"s1"`) || !strings.Contains(body, `"model":"opus"`) {
		t.Fatalf("switch body = %q", body)
	}

	waits.atLeast(t, time.Minute, "/supervisor/start", "/supervisor/switch")

	ref, err := c.RefreshModels(ctx, fleetID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := waits["/"+fleetID+"/api/v1/models/refresh"]; got <= 0 || got > 10*time.Second {
		t.Fatalf("the client gives a model refresh %v, want its own 10s", got)
	}
	if ref.Receipt != "Refreshing models…" || ref.Models.Current != "claude" {
		t.Fatalf("refresh = %+v", ref)
	}
	m.mu.Lock()
	body = m.body
	m.mu.Unlock()
	if body != "" {
		t.Fatalf("a refresh of every list sent %q", body)
	}

	if _, err := c.RefreshModels(ctx, fleetID, "claude"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	body = m.body
	m.mu.Unlock()
	if !strings.Contains(body, `"harness":"claude"`) {
		t.Fatalf("refresh body = %q", body)
	}
}

func TestHTTPClientPressesAWorkersKeys(t *testing.T) {
	srv, m := mutationServer(t)
	c := goldenClient(t, srv.URL)
	screen := "0123456789abcdef0123456789abcdef"
	ad, err := c.PressAttemptKeys(context.Background(), fleetID, "a1", "down enter", 9, 4, screen)
	if err != nil {
		t.Fatal(err)
	}
	if ad.Attempt.Ref != "a1" {
		t.Fatalf("attempt = %+v", ad.Attempt)
	}
	m.mu.Lock()
	body, paths := m.body, append([]string(nil), m.paths...)
	m.mu.Unlock()
	if len(paths) != 1 || paths[0] != "POST /api/v1/attempt/a1/keys" {
		t.Fatalf("requests = %v", paths)
	}
	if !strings.Contains(body, `"key":"down enter"`) || !strings.Contains(body, `"revision":9`) ||
		!strings.Contains(body, `"after":4`) || !strings.Contains(body, `"screen":"`+screen+`"`) {
		t.Fatalf("keys body = %q", body)
	}
}

func TestHTTPClientCleansAKeptWorktreeWithTheDigestItShowed(t *testing.T) {
	srv, m := mutationServer(t)
	c := goldenClient(t, srv.URL)
	digest := "0123456789abcdef0123456789abcdef"
	pressed, err := c.CleanAttempt(context.Background(), fleetID, "a1", true, digest)
	if err != nil {
		t.Fatal(err)
	}
	if pressed.Attempt.Ref != "a1" {
		t.Fatalf("attempt = %+v", pressed.Attempt)
	}
	m.mu.Lock()
	body, paths := m.body, append([]string(nil), m.paths...)
	m.mu.Unlock()
	if len(paths) != 1 || paths[0] != "POST /api/v1/attempt/a1/clean" {
		t.Fatalf("requests = %v", paths)
	}
	if !strings.Contains(body, `"discard":true`) || !strings.Contains(body, `"digest":"`+digest+`"`) {
		t.Fatalf("clean body = %q", body)
	}
}

func TestHTTPClientReportsAnAnswerItCouldNotReadBack(t *testing.T) {
	srv, m := mutationServer(t)
	m.mu.Lock()
	m.unread, m.warn = true, "the answer was saved, but its decision could not be read: the store went away; refresh to see it"
	m.mu.Unlock()
	ans, err := goldenClient(t, srv.URL).AnswerDecision(context.Background(), fleetID, "d1", "1. Yes, keep it", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ans.Decision.Ref != "" || ans.Body != "" || len(ans.Options) != 0 {
		t.Fatalf("answer = %+v", ans)
	}
	if ans.Warn != m.warn {
		t.Fatalf("warn = %q, want %q", ans.Warn, m.warn)
	}
}

func TestHTTPClientReportsAnAckItCouldNotReadBack(t *testing.T) {
	srv, m := mutationServer(t)
	m.mu.Lock()
	m.unread, m.warn = true, "the report was marked read, but its detail could not be read: the store went away; refresh to see it"
	m.mu.Unlock()
	ack, err := goldenClient(t, srv.URL).AckReport(context.Background(), fleetID, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if ack.Report.Ref != "" || len(ack.Delivered) != 0 {
		t.Fatalf("ack = %+v", ack)
	}
	if ack.Warn != m.warn {
		t.Fatalf("warn = %q, want %q", ack.Warn, m.warn)
	}
}

func TestHTTPClientReportsAnAttemptItCouldNotReadBack(t *testing.T) {
	srv, m := mutationServer(t)
	m.mu.Lock()
	m.unread, m.warn = true, "the press went through, but the attempt could not be read: the store went away; refresh to see it"
	m.mu.Unlock()
	pressed, err := goldenClient(t, srv.URL).PressAttemptKeys(context.Background(), fleetID, "a1", "down enter", 9, 4, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if pressed.Attempt.Ref != "" || len(pressed.Reports) != 0 {
		t.Fatalf("pressed = %+v", pressed)
	}
	if pressed.Warn != m.warn {
		t.Fatalf("warn = %q, want %q", pressed.Warn, m.warn)
	}
}

func TestHTTPClientReportsAControlThatOutranItsStatus(t *testing.T) {
	srv, m := mutationServer(t)
	m.mu.Lock()
	m.controlAccepted = true
	m.mu.Unlock()
	c := goldenClient(t, srv.URL)
	ctl, err := c.Supervise(context.Background(), fleetID, "interrupt", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if !ctl.Stale || ctl.Status.Supervisor != nil {
		t.Fatalf("control = %+v", ctl)
	}
	m.mu.Lock()
	body := m.body
	m.mu.Unlock()
	if !strings.Contains(body, `"ref":"s1"`) {
		t.Fatalf("interrupt body = %q", body)
	}
}

func TestPollDoesNotRememberAnAnswerTheWindowDiscarded(t *testing.T) {
	b := newFakeBoard()
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	c := &desktop.HTTPClient{
		Base:  srv.URL,
		Known: []desktop.Fleet{{ID: fleetID, Name: "fake"}},
		Token: func(string) (string, error) { return testToken, nil },
		HTTP:  srv.Client(),
	}
	ctx := context.Background()
	if _, err := c.Status(ctx, fleetID); err != nil {
		t.Fatal(err)
	}
	b.setStatus(func(st *desktop.Status) { st.Pill = "changed" })
	first, err := c.Poll(ctx, fleetID, desktop.BoardScreen, "", desktop.PollCursors{})
	if err != nil || !first.StatusFresh || first.Status.Pill != "changed" {
		t.Fatalf("first poll = %+v, %v", first, err)
	}
	second, err := c.Poll(ctx, fleetID, desktop.BoardScreen, "", desktop.PollCursors{})
	if err != nil {
		t.Fatal(err)
	}
	if !second.StatusFresh || second.Status.Pill != "changed" {
		t.Fatalf("the second poll sent the discarded answer's cursor: %+v", second)
	}
}

func TestPollKeepsTheDeadlineInItsError(t *testing.T) {
	b := newFakeBoard()
	b.mu.Lock()
	b.block, b.blockEntered, b.blockPath = make(chan struct{}), make(chan struct{}, 1), "/api/v1/status"
	b.mu.Unlock()
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	c := &desktop.HTTPClient{
		Base:  srv.URL,
		Known: []desktop.Fleet{{ID: fleetID, Name: "fake"}},
		Token: func(string) (string, error) { return testToken, nil },
		HTTP:  srv.Client(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := c.Poll(ctx, fleetID, desktop.BoardScreen, "", desktop.PollCursors{})
	b.mu.Lock()
	block := b.block
	b.mu.Unlock()
	close(block)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a timed-out poll lost its deadline: %v", err)
	}
}

func TestPollReadsOnlyTheOpenScreensData(t *testing.T) {
	type pollCase struct {
		screen desktop.Screen
		ref    string
		path   string
		data   string
		seen   func(desktop.Poll) bool
	}
	cases := []pollCase{
		{screen: desktop.BoardScreen, path: "/api/v1/tasks?all=1", data: `{"finished_count":7}`,
			seen: func(p desktop.Poll) bool { return p.ScreenFresh && p.Tasks.FinishedCount == 7 }},
		{screen: desktop.TaskScreen, ref: "t1", path: "/api/v1/task/t1", data: `{"task":{"ref":"t1"}}`,
			seen: func(p desktop.Poll) bool { return p.ScreenFresh && p.Task.Task.Ref == "t1" }},
		{screen: desktop.AttemptScreen, ref: "a1", path: "/api/v1/attempt/a1", data: `{"attempt":{"ref":"a1"}}`,
			seen: func(p desktop.Poll) bool { return p.ScreenFresh && p.Attempt.Attempt.Ref == "a1" }},
		{screen: desktop.DecisionScreen, ref: "d1", path: "/api/v1/decision/d1", data: `{"decision":{"ref":"d1"}}`,
			seen: func(p desktop.Poll) bool { return p.ScreenFresh && p.Decision.Decision.Ref == "d1" }},
		{screen: desktop.SkillsScreen},
	}
	data := map[string]string{}
	for _, tc := range cases {
		if tc.path != "" {
			data[tc.path] = tc.data
		}
	}
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/" + fleetID
		if r.URL.Path == prefix+"/proof" {
			proof(w, r)
			return
		}
		if c, err := r.Cookie("hand_board_" + fleetID); err != nil || c.Value != testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		rest := strings.TrimPrefix(r.URL.RequestURI(), prefix)
		got = append(got, rest)
		body, ok := data[rest]
		if !ok {
			body = "{}"
		}
		io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`","name":"fake"},"cursor":"`+rest+
			`","generated_at":"2026-11-09T12:00:00Z","data":`+body+`}`)
	}))
	t.Cleanup(srv.Close)
	c := &desktop.HTTPClient{
		Base:  srv.URL,
		Known: []desktop.Fleet{{ID: fleetID, Name: "fake"}},
		Token: func(string) (string, error) { return testToken, nil },
		HTTP:  srv.Client(),
	}
	ctx := context.Background()
	for _, tc := range cases {
		got = nil
		p, err := c.Poll(ctx, fleetID, tc.screen, tc.ref, desktop.PollCursors{})
		if err != nil {
			t.Fatalf("poll screen %d: %v", tc.screen, err)
		}
		if !p.StatusFresh {
			t.Fatalf("poll screen %d sent no status", tc.screen)
		}
		want := []string{"/api/v1/status", tc.path, "/api/v1/timeline"}
		if tc.screen != desktop.BoardScreen {
			want = []string{"/api/v1/status", tc.path, "/api/v1/tasks?all=1", "/api/v1/timeline"}
		}
		want = slices.DeleteFunc(want, func(path string) bool { return path == "" })
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("poll screen %d read %v, want %v", tc.screen, got, want)
		}
		if tc.screen != desktop.BoardScreen && (!p.TasksFresh || p.Tasks.FinishedCount != 7) {
			t.Fatalf("poll screen %d did not decode the tasks list: %+v", tc.screen, p.Tasks)
		}
		if tc.seen == nil {
			if p.ScreenFresh {
				t.Fatalf("poll screen %d read a screen it has", tc.screen)
			}
			continue
		}
		if !tc.seen(p) {
			t.Fatalf("poll screen %d decoded the wrong data: %+v", tc.screen, p)
		}
	}
}

func TestHTTPClientReportsACSRFRefusal(t *testing.T) {
	srv, m := mutationServer(t)
	m.badCSRF = true
	c := goldenClient(t, srv.URL)
	_, err := c.AnswerDecision(context.Background(), fleetID, "d1", "1. Yes, keep it", nil, "", nil)
	var api *desktop.APIError
	if !errors.As(err, &api) || api.Status != http.StatusForbidden || api.Code != "csrf_required" {
		t.Fatalf("error = %v", err)
	}
}

func TestAStaleIndexEntryDoesNotHideTheLegacyBookmark(t *testing.T) {
	root := t.TempDir()
	home, _ := writeLocal(t, root)
	legacy := filepath.Join(root, "fleets")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, fleetID), []byte(home+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index", fleetID), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	fleets := c.Fleets()
	if len(fleets) != 1 || fleets[0].ID != fleetID {
		t.Fatalf("fleets = %+v, want the legacy entry", fleets)
	}
}

func TestAReadProvesTheBoardOnce(t *testing.T) {
	srv, paths := goldenServer(t)
	c := goldenClient(t, srv.URL)
	if _, err := c.Task(context.Background(), fleetID, "t1"); err != nil {
		t.Fatal(err)
	}
	proofs := 0
	for _, p := range *paths {
		if strings.Contains(p, "/proof?") {
			proofs++
		}
	}
	if proofs != 1 {
		t.Fatalf("a task read proved the board %d times, want 1: %q", proofs, *paths)
	}
}

func TestTheSearchNeverStoresItsCursor(t *testing.T) {
	srv, _ := goldenServer(t)
	c := goldenClient(t, srv.URL)
	ctx := context.Background()
	if _, err := c.TaskSearch(ctx, fleetID, desktop.TaskSearchQuery{Q: "the"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Projects(ctx, fleetID); err != nil {
		t.Fatal(err)
	}
	if desktop.StoresCursor(c, "/tasks/search") {
		t.Error("the search stored its X-Hand-Cursor")
	}
	if desktop.StoresCursor(c, "/projects") {
		t.Error("the project list stored its X-Hand-Cursor")
	}
}
