package cli_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestBoardAnswersEveryPageWithTheLandingPage(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	base, _ := startBoard(t, h, "127.0.0.1")
	fleetURL := base + "/" + field(h.ok("init"), "id")
	get(t, fleetURL+"/api/v1/status")
	for _, u := range []string{base + "/", fleetURL + "/", fleetURL + "/tasks", base + "/nope"} {
		if page := get(t, u); page.code != http.StatusGone || !strings.Contains(page.body, "no web pages") {
			t.Fatalf("GET %s = %d %q", u, page.code, page.body)
		}
		res, err := http.DefaultClient.Do(navigation(t, u))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "<code>hand open</code>") {
			t.Fatalf("navigation to %s = %d %q", u, res.StatusCode, body)
		}
	}
	if proof := get(t, fleetURL+"/proof?nonce=x"); proof.code != http.StatusOK || strings.TrimSpace(proof.body) == "" {
		t.Fatalf("proof = %d %q", proof.code, proof.body)
	}
	if meta := get(t, base+"/api/v1/meta"); meta.code != http.StatusUnauthorized {
		t.Fatalf("api meta = %d %q", meta.code, meta.body)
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
