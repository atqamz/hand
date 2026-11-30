package cli_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoardServesItsPagesOnlyWithTheFlagOrTheVariable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		env  *string
		args []string
		on   bool
	}{
		{"nothing", nil, nil, false},
		{"empty variable", ptr(""), nil, false},
		{"variable 0", ptr("0"), nil, false},
		{"variable true", ptr("true"), nil, false},
		{"variable 1", ptr("1"), nil, true},
		{"flag", nil, []string{"--web"}, true},
		{"flag and variable", ptr("1"), []string{"--web"}, true},
		{"flag and variable 0", ptr("0"), []string{"--web"}, true},
		{"flag off", nil, []string{"--web=false"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := initWithProject(t)
			delete(h.vars, "HAND_WEB")
			if c.env != nil {
				h.vars["HAND_WEB"] = *c.env
			}
			base, _ := startBoard(t, h, "127.0.0.1", c.args...)
			fleetURL := base + "/" + field(h.ok("init"), "id")
			get(t, fleetURL+"/api/v1/status")
			tok, err := os.ReadFile(filepath.Join(h.home, "board.token"))
			if err != nil {
				t.Fatal(err)
			}
			token := strings.TrimSpace(string(tok))
			code, page := login(t, fleetURL, token)
			index := get(t, base+"/")
			if proof := get(t, fleetURL+"/proof?nonce=x"); proof.code != http.StatusOK || strings.TrimSpace(proof.body) == "" {
				t.Fatalf("proof = %d %q", proof.code, proof.body)
			}
			if meta := get(t, base+"/api/v1/meta"); meta.code != http.StatusUnauthorized {
				t.Fatalf("api meta = %d %q", meta.code, meta.body)
			}
			if c.on {
				if code != http.StatusOK || !strings.Contains(page, `data-page="fleet"`) || index.code != http.StatusOK || !strings.Contains(index.body, `class="fleets"`) {
					t.Fatalf("pages should be on: fleet page = %d, index = %d %q", code, index.code, index.body)
				}
				return
			}
			if code != http.StatusGone || index.code != http.StatusGone || !strings.Contains(page, "HAND_WEB=1") {
				t.Fatalf("pages should be off: fleet page = %d %q, index = %d", code, page, index.code)
			}
			res, err := http.DefaultClient.Do(navigation(t, fleetURL+"/"))
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "<code>hand open</code>") {
				t.Fatalf("navigation = %d %q", res.StatusCode, body)
			}
		})
	}
}

type reply struct {
	code int
	body string
}

func get(t *testing.T, url string) reply {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return reply{res.StatusCode, string(b)}
}

func navigation(t *testing.T, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Accept", "text/html")
	return req
}

func ptr(s string) *string { return &s }
