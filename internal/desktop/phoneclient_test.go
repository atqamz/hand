package desktop_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/atqamz/hand/internal/desktop"
)

const secondToken = "fedcba9876543210fedcba9876543210fedcba9876543210"

type companionBoard struct {
	mu     sync.Mutex
	proofs map[string]int
	method string
	path   string
	body   string
	csrf   string
	cookie map[string]string
}

func companionBoardServer(t *testing.T, tokens map[string]string, refuse map[string]int) (*httptest.Server, *companionBoard) {
	t.Helper()
	board := &companionBoard{proofs: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, tail, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		tail = "/" + tail
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch tail {
		case "/proof":
			board.mu.Lock()
			board.proofs[id]++
			board.mu.Unlock()
			if code, refused := refuse[id]; refused {
				w.WriteHeader(code)
				return
			}
			token, ok := tokens[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			mac := hmac.New(sha256.New, []byte(token))
			mac.Write([]byte(r.URL.Query().Get("nonce")))
			io.WriteString(w, hex.EncodeToString(mac.Sum(nil)))
		case "/api/v1/session":
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+id+`","name":"golden"},"cursor":"c","generated_at":"x","data":{"csrf":"`+testToken+`"}}`)
		default:
			raw, _ := io.ReadAll(r.Body)
			cookie := map[string]string{}
			for _, ck := range r.Cookies() {
				cookie[ck.Name] = ck.Value
			}
			board.mu.Lock()
			board.method, board.path, board.body = r.Method, tail, string(raw)
			board.csrf, board.cookie = r.Header.Get("X-Hand-CSRF"), cookie
			board.mu.Unlock()
			if tail == "/api/v1/phone/app" {
				io.WriteString(w, `{"version":1,"fleet":{"id":"`+id+`","name":"golden"},"cursor":"c","generated_at":"x","data":{"app":{"link":"handboard://c#x","fleets":[{"id":"`+fleetID+`","name":"golden"},{"id":"`+secondID+`","name":"kiln"}],"expires_at":"2026-11-24T10:05:00Z"},"fleets":[],"devices":[]}}`)
				return
			}
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+id+`","name":"golden"},"cursor":"c","generated_at":"x","data":{"fleets":[],"devices":[]}}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, board
}

func twoFleetClient(t *testing.T, base string, tokens map[string]string, paired bool) *desktop.HTTPClient {
	t.Helper()
	return &desktop.HTTPClient{
		Base:   base,
		Paired: paired,
		Known:  []desktop.Fleet{{ID: fleetID, Name: "golden"}, {ID: secondID, Name: "kiln"}},
		Token: func(fleet string) (string, error) {
			token, ok := tokens[fleet]
			if !ok {
				return "", errors.New("no token")
			}
			return token, nil
		},
		HTTP: http.DefaultClient,
	}
}

func TestHTTPClientSendsTheTickedFleetsToThePhoneAppRoute(t *testing.T) {
	tokens := map[string]string{fleetID: testToken, secondID: secondToken}
	srv, board := companionBoardServer(t, tokens, nil)
	c := twoFleetClient(t, srv.URL, tokens, false)
	got, err := c.PhoneApp(context.Background(), fleetID, desktop.PhoneAppRequest{Fleets: []string{secondID}})
	if err != nil {
		t.Fatal(err)
	}
	board.mu.Lock()
	defer board.mu.Unlock()
	if board.method != http.MethodPost || board.path != "/api/v1/phone/app" || board.body != `{"fleets":["`+secondID+`"]}` || board.csrf != testToken {
		t.Fatalf("the board saw %s %s %q csrf %q", board.method, board.path, board.body, board.csrf)
	}
	if board.cookie["hand_board_"+fleetID] != testToken || board.cookie["hand_board_"+secondID] != secondToken || len(board.cookie) != 2 {
		t.Fatalf("the board saw cookies %v", board.cookie)
	}
	if board.proofs[fleetID] == 0 || board.proofs[secondID] == 0 {
		t.Fatalf("the proofs seen = %v", board.proofs)
	}
	if got.App == nil || len(got.App.Fleets) != 2 || got.App.Link.Reveal() != "handboard://c#x" {
		t.Fatalf("answer = %+v", got.App)
	}
}

func TestHTTPClientProvesAndSendsEveryLocalFleetOnTheCompanionRead(t *testing.T) {
	tokens := map[string]string{fleetID: testToken, secondID: secondToken}
	srv, board := companionBoardServer(t, tokens, nil)
	c := twoFleetClient(t, srv.URL, tokens, false)
	if _, err := c.Phone(context.Background(), fleetID); err != nil {
		t.Fatal(err)
	}
	board.mu.Lock()
	defer board.mu.Unlock()
	if board.method != http.MethodGet || board.path != "/api/v1/phone" {
		t.Fatalf("the board saw %s %s", board.method, board.path)
	}
	if board.cookie["hand_board_"+fleetID] != testToken || board.cookie["hand_board_"+secondID] != secondToken || len(board.cookie) != 2 {
		t.Fatalf("the board saw cookies %v", board.cookie)
	}
	if board.proofs[fleetID] == 0 || board.proofs[secondID] == 0 {
		t.Fatalf("the proofs seen = %v", board.proofs)
	}
}

func TestAPairedClientSendsOnlyItsOwnPhoneCookie(t *testing.T) {
	tokens := map[string]string{fleetID: testToken, secondID: secondToken}
	srv, board := companionBoardServer(t, tokens, nil)
	c := twoFleetClient(t, srv.URL, tokens, true)
	if _, err := c.Phone(context.Background(), fleetID); err != nil {
		t.Fatal(err)
	}
	board.mu.Lock()
	defer board.mu.Unlock()
	if len(board.cookie) != 1 || board.cookie["hand_phone_"+fleetID] != testToken {
		t.Fatalf("the board saw cookies %v", board.cookie)
	}
	if len(board.proofs) != 0 {
		t.Fatalf("a paired client asked for a proof: %v", board.proofs)
	}
}

func TestAFleetWithNoTokenIsLeftOutOfTheCompanionRead(t *testing.T) {
	tokens := map[string]string{fleetID: testToken, secondID: secondToken}
	srv, board := companionBoardServer(t, tokens, nil)
	c := twoFleetClient(t, srv.URL, map[string]string{fleetID: testToken}, false)
	got, err := c.Phone(context.Background(), fleetID)
	if err != nil {
		t.Fatal(err)
	}
	board.mu.Lock()
	defer board.mu.Unlock()
	if len(board.cookie) != 1 || board.cookie["hand_board_"+fleetID] != testToken {
		t.Fatalf("the board saw cookies %v", board.cookie)
	}
	if board.proofs[secondID] != 0 {
		t.Fatalf("the fleet with no token was proved: %v", board.proofs)
	}
	if len(got.Unverified) != 1 || got.Unverified[0] != "kiln" {
		t.Fatalf("unverified = %v, want the fleet whose token could not be read", got.Unverified)
	}
}

func TestAFleetWhoseProofIsRefusedIsLeftOutOfTheCompanionRead(t *testing.T) {
	for _, refusal := range []struct {
		name string
		code int
	}{
		{"not found", http.StatusNotFound},
		{"server error", http.StatusInternalServerError},
	} {
		t.Run(refusal.name, func(t *testing.T) {
			tokens := map[string]string{fleetID: testToken, secondID: secondToken}
			srv, board := companionBoardServer(t, tokens, map[string]int{secondID: refusal.code})
			c := twoFleetClient(t, srv.URL, tokens, false)
			got, err := c.Phone(context.Background(), fleetID)
			if err != nil {
				t.Fatalf("the read failed over a refused fleet: %v", err)
			}
			board.mu.Lock()
			defer board.mu.Unlock()
			if len(board.cookie) != 1 || board.cookie["hand_board_"+fleetID] != testToken {
				t.Fatalf("the board saw cookies %v", board.cookie)
			}
			if _, sent := board.cookie["hand_board_"+secondID]; sent {
				t.Fatalf("the refused fleet's cookie was sent: %v", board.cookie)
			}
			if board.proofs[secondID] == 0 {
				t.Fatalf("the refused fleet was not proved: %v", board.proofs)
			}
			if len(got.Unverified) != 1 || got.Unverified[0] != "kiln" {
				t.Fatalf("unverified = %v, want kiln", got.Unverified)
			}
		})
	}
}

func writeLocalFleets(t *testing.T, tokens map[string]string, base string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "index"), 0o700); err != nil {
		t.Fatal(err)
	}
	for id, token := range tokens {
		home := filepath.Join(t.TempDir(), id)
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "hand.db"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if token != "" {
			if err := os.WriteFile(filepath.Join(home, "board.token"), []byte(token+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(root, "index", id), []byte(home+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "board.addr"), []byte(strings.TrimPrefix(base, "http://")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func localCompanionServer(t *testing.T, tokens, names map[string]string, refuse func(string) int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, tail, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		envelope := func(data string) {
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+id+`","name":"`+names[id]+`"},"cursor":"c","generated_at":"x","data":`+data+`}`)
		}
		switch "/" + tail {
		case "/proof":
			if code := refuse(id); code != 0 {
				w.WriteHeader(code)
				return
			}
			mac := hmac.New(sha256.New, []byte(tokens[id]))
			mac.Write([]byte(r.URL.Query().Get("nonce")))
			io.WriteString(w, hex.EncodeToString(mac.Sum(nil)))
		case "/api/v1/status":
			if names[id] == "" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			envelope(`{}`)
		default:
			envelope(`{"fleets":[],"devices":[]}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func localClient(t *testing.T, tokens, names map[string]string, refuse func(string) int) *desktop.HTTPClient {
	t.Helper()
	root := writeLocalFleets(t, tokens, localCompanionServer(t, tokens, names, refuse))
	c, err := desktop.NewLocal(func(key string) string {
		if key == "SECONDHAND_HOME" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	app := desktop.New(func() (desktop.ReadModel, error) { return c, nil })
	app.Refresh()
	return c
}

func namedFleet(c *desktop.HTTPClient, id string) string {
	for _, f := range c.Fleets() {
		if f.ID == id {
			return f.Name
		}
	}
	return ""
}

func TestAnUnverifiedFleetIsNamedByItsDiscoveredName(t *testing.T) {
	tokens := map[string]string{fleetID: testToken, secondID: secondToken}
	names := map[string]string{fleetID: "golden", secondID: "kiln"}
	var mu sync.Mutex
	refused := ""
	c := localClient(t, tokens, names, func(id string) int {
		mu.Lock()
		defer mu.Unlock()
		if id == refused {
			return http.StatusNotFound
		}
		return 0
	})
	if got := namedFleet(c, secondID); got != "kiln" {
		t.Fatalf("the discovered fleet is named %q, want the board's name", got)
	}
	mu.Lock()
	refused = secondID
	mu.Unlock()
	got, err := c.Phone(context.Background(), fleetID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Unverified) != 1 || got.Unverified[0] != "kiln" {
		t.Fatalf("unverified = %v, want the name the page shows", got.Unverified)
	}
}

func TestAnUnverifiedFleetWithoutADiscoveredNameIsNamedByItsID(t *testing.T) {
	tokens := map[string]string{fleetID: testToken, secondID: ""}
	names := map[string]string{fleetID: "golden", secondID: "kiln"}
	c := localClient(t, tokens, names, func(string) int { return 0 })
	if got := namedFleet(c, secondID); got != secondID {
		t.Fatalf("the tokenless fleet is named %q, want its id", got)
	}
	got, err := c.Phone(context.Background(), fleetID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Unverified) != 1 || got.Unverified[0] != secondID {
		t.Fatalf("unverified = %v, want the fleet's id when it has no name", got.Unverified)
	}
}

func TestTheRouterHandsDiscoveredNamesToTheClientsItReads(t *testing.T) {
	tokens := map[string]string{fleetID: testToken, secondID: secondToken}
	c := localClient(t, tokens, map[string]string{fleetID: "golden", secondID: "kiln"}, func(string) int { return 0 })
	r := desktop.NewRouter(c)
	r.LearnNames(map[string]string{secondID: "forge"})
	if got := namedFleet(c, secondID); got != "forge" {
		t.Fatalf("the client reads the fleet as %q, want the name the router handed on", got)
	}
}
