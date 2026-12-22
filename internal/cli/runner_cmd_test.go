package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/desktop/remote"
	"github.com/atqamz/hand/internal/state"
)

const (
	runnerHost  = "4d92adf6fd9076ddd383c22e08f6ac6fb0ce48210b69c0f954e7e199b4d96ed6"
	runnerOther = "7c01adf6fd9076ddd383c22e08f6ac6fb0ce48210b69c0f954e7e199b4d96ed6"
	runnerFleet = "f00000000e0aa"
	runnerCode  = "K7QM3XRD2P"
	runnerCook  = "1.0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func runnerLinkFor(head, host string) string {
	return head + "v=1&e=" + host + "&f=" + runnerFleet + "&c=" + runnerCode
}

func TestRunnerLinkPrintsTheHostsLinkAndNothingElse(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := field(h.ok("init"), "id")
	if _, _, code := h.run("runner", "link"); code != 3 {
		t.Fatalf("no board: code=%d", code)
	}
	raw, err := os.ReadFile(filepath.Join(h.home, "board.token"))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(raw))
	link := runnerLinkFor("handboard://r#", runnerHost)
	var posted bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/" + id
		reply := func(status int, v any) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		if r.URL.Path == prefix+"/proof" {
			_, _ = w.Write([]byte(board.Proof(token, r.URL.Query().Get("nonce"))))
			return
		}
		if c, err := r.Cookie("hand_board_" + id); err != nil || c.Value != token {
			reply(http.StatusForbidden, board.APIErrorResponse{Error: board.APIError{Status: 403, Code: "forbidden", Message: "no session"}})
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == prefix+"/api/v1/session":
			reply(http.StatusOK, board.APIEnvelope{Version: 1, Data: board.APISession{CSRF: "csrf-1"}})
		case r.Method == http.MethodPost && r.URL.Path == prefix+"/api/v1/runners/link" && r.Header.Get("X-Hand-CSRF") == "csrf-1":
			posted = true
			reply(http.StatusOK, board.APIEnvelope{Version: 1, Data: board.APIRunnerLink{Link: link, ExpiresAt: "2026-09-26T00:05:00Z"}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	if err := os.WriteFile(addrFile(h), []byte(strings.TrimPrefix(srv.URL, "http://")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := h.run("runner", "link")
	if code != 0 || !posted || field(out, "link") != link || field(out, "expires") != "2026-09-26T00:05:00Z" || errOut != "" {
		t.Fatalf("code=%d posted=%v out=%q stderr=%q", code, posted, out, errOut)
	}
	for _, args := range [][]string{{"runner"}, {"runner", "link", "extra"}, {"runner", "nope"}, {"runner", "list", "extra"}, {"runner", "join"}, {"runner", "join", "a", "b"}} {
		if _, _, code := h.run(args...); code != 2 {
			t.Fatalf("%q: code=%d, want 2", args, code)
		}
	}
}

func TestRunnerListShowsPairedRunnersAndAVersionThatDiffers(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	out := h.ok("runner", "list")
	if !strings.Contains(out, "runners") || strings.Contains(out, "laptop") {
		t.Fatalf("empty list: %q", out)
	}
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	rn, err := st.AddRunner(context.Background(), "laptop", "iroh:"+runnerHost, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetRunnerState(context.Background(), rn.ID, "connected", "v0.0.0-old"); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	out = h.ok("runner", "list")
	if !strings.Contains(out, "laptop") || !strings.Contains(out, "connected") || !strings.Contains(out, "v0.0.0-old") || !strings.Contains(out, "needs update") || strings.Contains(out, runnerHost) {
		t.Fatalf("list = %q", out)
	}
}

type joinRig struct {
	h      *harness
	called int
	status int
	body   string
}

func newJoinRig(t *testing.T) *joinRig {
	t.Helper()
	j := &joinRig{h: newHarness(t), status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		j.called++
		w.WriteHeader(j.status)
		_, _ = w.Write([]byte(j.body))
	}))
	t.Cleanup(srv.Close)
	old := *cli.RunnerDial
	*cli.RunnerDial = func(context.Context, remote.Link, string) (string, func(), error) {
		return strings.TrimPrefix(srv.URL, "http://"), func() {}, nil
	}
	t.Cleanup(func() { *cli.RunnerDial = old })
	return j
}

func (j *joinRig) paired(version string) string {
	return `{"data":{"runner":"laptop","fleet":"` + runnerFleet + `","fleet_name":"Fleet","cookie_name":"hand_runner_` + runnerFleet + `","cookie_value":"` + runnerCook + `","version":"` + version + `"}}`
}

func (j *joinRig) run(stdin string, args ...string) (string, string, int) {
	j.h.in = strings.NewReader(stdin)
	return j.h.run(args...)
}

func (j *joinRig) grant() string {
	return filepath.Join(j.h.vars["SECONDHAND_HOME"], "runner", runnerFleet, "grant.json")
}

func TestRunnerJoinNeedsATypedYesAndKeepsTheGrantPrivate(t *testing.T) {
	j := newJoinRig(t)
	link := runnerLinkFor("handboard://r#", runnerHost)
	_, errOut, code := j.run("no\n", "runner", "join", "--name", "laptop", link)
	if code == 0 || j.called != 0 || !strings.Contains(errOut, runnerHost) || !strings.Contains(errOut, "not confirmed") {
		t.Fatalf("not confirmed: code=%d called=%d stderr=%q", code, j.called, errOut)
	}
	if _, err := os.Stat(j.grant()); err == nil {
		t.Fatal("a grant was kept without a yes")
	}
	_, _, code = j.run("", "runner", "join", "--name", "laptop", link)
	if code == 0 || j.called != 0 {
		t.Fatalf("no input: code=%d called=%d", code, j.called)
	}
	j.body = j.paired(cli.BuildID())
	out, errOut, code := j.run("yes\n", "runner", "join", "--name", "laptop", link)
	if code != 0 || j.called != 1 || field(out, "joined") != "laptop" || field(out, "host") != runnerHost || field(out, "fleet") != runnerFleet {
		t.Fatalf("joined: code=%d called=%d out=%q stderr=%q", code, j.called, out, errOut)
	}
	if strings.Contains(out+errOut, runnerCook) || strings.Contains(out+errOut, runnerCode) {
		t.Fatalf("a credential was printed: %q %q", out, errOut)
	}
	st, err := os.Stat(j.grant())
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("grant mode = %v", st.Mode().Perm())
	}
	_, errOut, code = j.run("yes\n", "runner", "join", "--name", "laptop", runnerLinkFor("handboard://r#", runnerOther))
	if code == 0 || j.called != 1 || !strings.Contains(errOut, "another host") {
		t.Fatalf("another host: code=%d called=%d stderr=%q", code, j.called, errOut)
	}
}

func TestRunnerJoinReadsTheLinkFromStdinAndRefusesACompanionLink(t *testing.T) {
	j := newJoinRig(t)
	j.body = j.paired(cli.BuildID())
	_, errOut, code := j.run(runnerLinkFor("handboard://c#", runnerHost)+"\nyes\n", "runner", "join", "--name", "laptop", "-")
	if code != 2 || j.called != 0 || !strings.Contains(errOut, "Companion") {
		t.Fatalf("companion link: code=%d called=%d stderr=%q", code, j.called, errOut)
	}
	_, _, code = j.run(runnerLinkFor("handboard://r#", runnerHost)+"\nyes\n", "runner", "join", "--name", "laptop", "-")
	if code != 0 || j.called != 1 {
		t.Fatalf("stdin link: code=%d called=%d", code, j.called)
	}
	_, _, code = j.run("yes\n", "runner", "join", "--name", "Bad Name", runnerLinkFor("handboard://r#", runnerHost))
	if code != 2 {
		t.Fatalf("bad name: code=%d", code)
	}
}

func TestRunnerJoinFailsLoudlyOnAVersionMismatch(t *testing.T) {
	j := newJoinRig(t)
	j.status = http.StatusConflict
	j.body = `{"error":{"status":409,"code":"needs_update","message":"the host runs hand v9.9.9"}}`
	_, errOut, code := j.run("yes\n", "runner", "join", "--name", "laptop", runnerLinkFor("handboard://r#", runnerHost))
	if code == 0 || !strings.Contains(errOut, "needs update") || !strings.Contains(errOut, "v9.9.9") {
		t.Fatalf("host refused: code=%d stderr=%q", code, errOut)
	}
	j.status = http.StatusOK
	j.body = j.paired("v9.9.9")
	_, errOut, code = j.run("yes\n", "runner", "join", "--name", "laptop", runnerLinkFor("handboard://r#", runnerHost))
	if code == 0 || !strings.Contains(errOut, "needs update") {
		t.Fatalf("answer from another version: code=%d stderr=%q", code, errOut)
	}
	if _, err := os.Stat(j.grant()); err == nil {
		t.Fatal("a grant was kept after a version mismatch")
	}
}
