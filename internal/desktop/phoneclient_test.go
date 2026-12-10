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
