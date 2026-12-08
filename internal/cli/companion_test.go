package cli_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/cli"
)

type phoneBoard struct {
	h      *harness
	id     string
	token  string
	status int
	posted chan string
}

func newPhoneBoard(t *testing.T) *phoneBoard {
	t.Helper()
	h := newHarness(t)
	id := field(h.ok("init"), "id")
	if _, _, code := h.run("companion", "code", "--base", "https://host.tailnet.example"); code != 3 {
		t.Fatalf("no board: code=%d", code)
	}
	raw, err := os.ReadFile(filepath.Join(h.home, "board.token"))
	if err != nil {
		t.Fatal(err)
	}
	p := &phoneBoard{h: h, id: id, token: strings.TrimSpace(string(raw)), status: http.StatusOK, posted: make(chan string, 1)}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	if err := os.WriteFile(addrFile(h), []byte(strings.TrimPrefix(srv.URL, "http://")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *phoneBoard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	prefix := "/" + p.id
	reply := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch r.URL.Path {
	case prefix + "/proof":
		_, _ = w.Write([]byte(board.Proof(p.token, r.URL.Query().Get("nonce"))))
		return
	}
	if c, err := r.Cookie("hand_board_" + p.id); err != nil || c.Value != p.token {
		reply(http.StatusForbidden, board.APIErrorResponse{Error: board.APIError{Status: 403, Code: "forbidden", Message: "no session"}})
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == prefix+"/api/v1/session":
		reply(http.StatusOK, board.APIEnvelope{Version: 1, Data: board.APISession{CSRF: "csrf-1"}})
	case r.Method == http.MethodPost && r.URL.Path == prefix+"/api/v1/phone/code":
		if r.Header.Get("X-Hand-CSRF") != "csrf-1" {
			reply(http.StatusForbidden, board.APIErrorResponse{Error: board.APIError{Status: 403, Code: "csrf_required", Message: "csrf"}})
			return
		}
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		p.posted <- in["base"]
		if p.status != http.StatusOK {
			reply(p.status, board.APIErrorResponse{Error: board.APIError{Status: p.status, Code: "forbidden", Message: "a paired Companion cannot manage Companions;\nuse the host's session"}})
			return
		}
		reply(http.StatusOK, board.APIEnvelope{Version: 1, Data: board.APIPhone{Code: &board.APIPhoneCode{Code: "K7QM3XRD2P", ExpiresAt: "2026-11-24T10:05:00Z"}}})
	default:
		http.NotFound(w, r)
	}
}

func (p *phoneBoard) run() (string, string, int) {
	var out, errOut strings.Builder
	code := cli.Run([]string{"companion", "code", "--base", "https://host.tailnet.example"}, p.h.env(&out, &errOut))
	return out.String(), errOut.String(), code
}

func TestCompanionCodeOutput(t *testing.T) {
	t.Parallel()
	p := newPhoneBoard(t)
	out, _, code := p.run()
	if base := <-p.posted; base != "https://host.tailnet.example" {
		t.Fatalf("posted base %q", base)
	}
	if code != 0 || field(out, "code") != "K7QM3XRD2P" || field(out, "expires") != "2026-11-24T10:05:00Z" || strings.Contains(out, "link") || strings.Contains(out, "qr") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestCompanionCodeRefusals(t *testing.T) {
	t.Parallel()
	p := newPhoneBoard(t)
	p.status = http.StatusForbidden
	out, errOut, code := p.run()
	<-p.posted
	if code != 1 || out != "" || strings.Count(strings.TrimSpace(errOut), "\n") != 0 || !strings.Contains(errOut, "refused (403)") {
		t.Fatalf("refused: code=%d out=%q stderr=%q", code, out, errOut)
	}
	if err := os.Remove(addrFile(p.h)); err != nil {
		t.Fatal(err)
	}
	out, errOut, code = p.run()
	if code != 3 || out != "" || !strings.Contains(errOut, "no board is running") {
		t.Fatalf("down: code=%d out=%q stderr=%q", code, out, errOut)
	}
	h := newHarness(t)
	h.ok("init")
	for _, args := range [][]string{{"companion"}, {"companion", "code"}, {"companion", "code", "extra", "--base", "https://x.example"}, {"companion", "nope"}} {
		if _, _, code := h.run(args...); code != 2 {
			t.Fatalf("%q: code=%d, want 2", args, code)
		}
	}
}

func TestCompanionCodeLive(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	startBoard(t, h, "127.0.0.1")
	out, errOut, code := h.run("companion", "code", "--base", "https://host.example")
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if field(out, "code") == "" || strings.Contains(out, "link") || strings.Contains(out, "/pair") {
		t.Fatalf("out=%q", out)
	}
}
