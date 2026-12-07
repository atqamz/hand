package board_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/sidecar"
)

const (
	appEndpoint = "4d92adf6fd9076ddd383c22e08f6ac6fb0ce48210b69c0f954e7e199b4d96ed6"
	appRelay    = "https://relay.example.test:7842/"
)

var (
	appCodeRe = regexp.MustCompile(`&c=([0-9A-Z]{10})`)
	appLinkRe = regexp.MustCompile(`handboard://[^"<\s]+`)
)

func redactAppPage(page string) string { return appLinkRe.ReplaceAllString(page, "handboard://…") }

func appRig(t *testing.T, st *sidecar.Status) (*companionRig, string) {
	t.Helper()
	p := &companionRig{t: t, fx: newFixture(t), now: companionEpoch}
	p.fx.options.Now = func() time.Time {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.now
	}
	f, err := p.fx.st.Fleet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p.fx.options.Base = "/" + f.ID
	if st != nil {
		p.fx.options.Iroh = func() sidecar.Status { return *st }
	}
	p.h = p.fx.handler()
	return p, f.ID
}

func (p *companionRig) hostAt(id string) *http.Cookie {
	return &http.Cookie{Name: "hand_board_" + id, Value: token}
}

func (p *companionRig) appCode(id string) (string, string) {
	p.t.Helper()
	rec := p.appPost(id)
	var got struct {
		Data struct {
			App *struct{ Link string } `json:"app"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil || got.Data.App == nil {
		p.t.Fatalf("phone/app = %d:\n%s", rec.Code, redactAppPage(rec.Body.String()))
	}
	m := appCodeRe.FindStringSubmatch(got.Data.App.Link)
	if m == nil {
		p.t.Fatalf("the app link has no code: %s", redactAppPage(got.Data.App.Link))
	}
	return got.Data.App.Link, m[1]
}

func (p *companionRig) appPost(id string) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.json("POST", "/api/v1/phone/app", nil, token, p.hostAt(id), nil)
}

func TestANewHandAppCodeCancelsTheOneBefore(t *testing.T) {
	p, id := appRig(t, &sidecar.Status{State: sidecar.Ready, ID: appEndpoint, Relay: appRelay})
	_, first := p.appCode(id)
	_, second := p.appCode(id)
	if first == second {
		t.Fatal("a new Hand app code reused the old one")
	}
	if rec := p.tryPairAt(id, first); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "That code is not right") {
		t.Fatalf("the cancelled code = %d:\n%s", rec.Code, rec.Body.String())
	}
	if rec := p.tryPairAt(id, second); rec.Code != http.StatusSeeOther {
		t.Fatalf("the new code = %d:\n%s", rec.Code, rec.Body.String())
	}
	if rec := p.tryPairAt(id, second); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "already used") {
		t.Fatalf("a used code = %d:\n%s", rec.Code, rec.Body.String())
	}
}

func TestAHandAppCodeExpiresAfterFiveMinutes(t *testing.T) {
	p, id := appRig(t, &sidecar.Status{State: sidecar.Ready, ID: appEndpoint, Relay: appRelay})
	_, code := p.appCode(id)
	p.advance(5*time.Minute + time.Second)
	if rec := p.tryPairAt(id, code); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "expired") {
		t.Fatalf("an expired Hand app code = %d:\n%s", rec.Code, rec.Body.String())
	}
}

func (p *companionRig) tryPairAt(id, code string) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do("POST", "/pair", url.Values{"code": {code}, "name": {"Pixel"}}, nil, nil)
}

func TestTheHandAppLinkNeedsASidecarWithARelay(t *testing.T) {
	for name, st := range map[string]*sidecar.Status{
		"no sidecar": nil,
		"starting":   {State: sidecar.Starting},
		"no relay":   {State: sidecar.Ready, ID: appEndpoint, Relay: "none"},
		"failed":     {State: sidecar.Failed, Reason: "x"},
	} {
		p, id := appRig(t, st)
		rec := p.appPost(id)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "handboard://") {
			t.Errorf("%s: phone/app = %d and shows a link", name, rec.Code)
		}
	}
}
func TestTheHandAppFlowLogsNoCodeOrLink(t *testing.T) {
	var buf bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(previous) })
	p, id := appRig(t, &sidecar.Status{State: sidecar.Ready, ID: appEndpoint, Relay: appRelay})
	_, code := p.appCode(id)
	p.tryPairAt(id, code)
	p.tryPairAt(id, "AAAAA-AAAAA")
	if got := buf.String(); strings.Contains(got, code) || strings.Contains(got, "handboard://") {
		t.Fatalf("the board logged %q", got)
	}
}

func TestTheHandAppLinkIsCanonicalShortAndNeverCached(t *testing.T) {
	p, id := appRig(t, &sidecar.Status{State: sidecar.Ready, ID: appEndpoint, Relay: appRelay})
	link, code := p.appCode(id)
	want := "handboard://c#v=1&e=" + appEndpoint + "&f=" + id + "&c=" + code + "&r=https%3A%2F%2Frelay.example.test%3A7842%2F"
	if link != want {
		t.Fatalf("link = %q, want %q", redactAppPage(link), redactAppPage(want))
	}
	if rec := p.appPost(id); rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if len(want) > 213 {
		t.Fatalf("the link is %d bytes", len(want))
	}
}

func TestTheHandAppLinkCarriesTheHostName(t *testing.T) {
	p, id := appRig(t, &sidecar.Status{State: sidecar.Ready, ID: appEndpoint, Relay: appRelay})
	p.fx.options.HostName = "work-laptop"
	p.h = p.fx.handler()
	link, code := p.appCode(id)
	want := "handboard://c#v=1&e=" + appEndpoint + "&f=" + id + "&c=" + code + "&r=https%3A%2F%2Frelay.example.test%3A7842%2F&n=work-laptop"
	if link != want {
		t.Fatalf("link = %q, want %q", redactAppPage(link), redactAppPage(want))
	}
}
