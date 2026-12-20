package board_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func TestNoGetARemotePhoneSessionReachesChangesAnything(t *testing.T) {
	p := newCompanionRig(t)
	p.fx.supervisor(t, state.AttemptRunning, "gen-1")
	seed(t, p.fx.st)
	companion := p.pair()
	ctx := context.Background()
	before := func() (int64, []state.Device, state.Decision, state.Report) {
		seq, err := p.fx.st.LastEventSeq(ctx)
		if err != nil {
			t.Fatal(err)
		}
		devices, err := p.fx.st.Devices(ctx)
		if err != nil {
			t.Fatal(err)
		}
		d, err := p.fx.st.Decision(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.fx.st.Report(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		return seq, devices, d, r
	}
	seq, devices, decision, report := before()

	reads := []string{"/api/v1/status", "/api/v1/tasks", "/api/v1/supervisor", "/api/v1/doc/", "/alerts/feed?after=0"}
	for _, path := range reads {
		for _, method := range []string{"GET", "HEAD"} {
			if rec := p.do(method, path, nil, companion, viaServe); rec.Code >= 500 {
				t.Errorf("%s %s = %d", method, path, rec.Code)
			}
		}
	}
	req := httptest.NewRequest("GET", "/api/v1/events", nil)
	watch, cancel := context.WithTimeout(req.Context(), 200*time.Millisecond)
	defer cancel()
	req = req.WithContext(watch)
	req.AddCookie(companion)
	for k, v := range viaServe {
		req.Header.Set(k, v)
	}
	p.h.ServeHTTP(httptest.NewRecorder(), req)

	actions := []string{"/api/v1/supervisor/start", "/api/v1/supervisor/resume", "/api/v1/supervisor/stop", "/api/v1/supervisor/interrupt", "/api/v1/supervisor/force", "/api/v1/supervisor/keys", "/api/v1/supervisor/switch", "/api/v1/models/refresh", "/api/v1/attempt/a1/keys", "/api/v1/attempt/a1/clean"}
	for _, path := range actions {
		for _, method := range []string{"GET", "HEAD"} {
			if rec := p.do(method, path, nil, companion, viaServe); rec.Code < http.StatusBadRequest {
				t.Errorf("%s %s = %d, want a refusal", method, path, rec.Code)
			}
		}
	}

	seq2, devices2, decision2, report2 := before()
	if seq2 != seq || len(devices2) != len(devices) || decision2.Status != decision.Status || report2.AckedAt != report.AckedAt {
		t.Fatalf("a GET changed the store: events %d to %d, devices %d to %d, decision %q to %q, report acked %q to %q", seq, seq2, len(devices), len(devices2), decision.Status, decision2.Status, report.AckedAt, report2.AckedAt)
	}
	if len(p.fx.srv.Calls("agent.send")) != 0 {
		t.Fatal("a GET reached the supervisor")
	}
}

func TestAPairPostNeedsACodeNotACookie(t *testing.T) {
	p := newCompanionRig(t)
	companion := p.pair()
	before, _ := p.fx.st.Devices(context.Background())
	for name, form := range map[string]url.Values{"no code": {"name": {"Pixel"}}, "a wrong code": {"code": {"AAAAA-AAAAA"}, "name": {"Pixel"}}} {
		rec := p.do("POST", "/pair", form, companion, viaServe)
		if rec.Code != http.StatusForbidden || len(rec.Result().Cookies()) != 0 {
			t.Errorf("pairing with %s and a phone cookie = %d with cookies %v", name, rec.Code, rec.Result().Cookies())
		}
	}
	if after, _ := p.fx.st.Devices(context.Background()); len(after) != len(before) {
		t.Fatalf("a refused pairing added a phone: %d to %d", len(before), len(after))
	}
}
