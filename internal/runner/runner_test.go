package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop/remote"
)

const (
	hostID  = "4d92aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa6ed6"
	otherID = "7c01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa9f20"
	fleetID = "f0123456789ab"
	secret  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func link(t *testing.T, head, host string) string {
	t.Helper()
	return head + "v=1&e=" + host + "&f=" + fleetID + "&c=2345678ABC"
}

func TestParseLinkReadsARunnerLinkAndRefusesACompanionLink(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		err        error
		bad        bool
	}{
		{"runner", link(t, "handboard://r#", hostID), nil, false},
		{"runner with spaces around", "  " + link(t, "handboard://r#", hostID) + "\n", nil, false},
		{"companion", link(t, "handboard://c#", hostID), ErrCompanionLink, false},
		{"other head", "handboard://x#v=1", nil, true},
		{"not a link", "hello", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, err := ParseLink(tc.text)
			switch {
			case tc.err != nil:
				if !errors.Is(err, tc.err) {
					t.Fatalf("err = %v, want %v", err, tc.err)
				}
			case tc.bad:
				if err == nil {
					t.Fatal("parsed")
				}
			default:
				if err != nil || l.Host != hostID || l.Fleet != fleetID || l.Code() != "2345678ABC" {
					t.Fatalf("link = %v, err %v", l, err)
				}
			}
		})
	}
}

func TestAGrantIsKeptAtMode0600AndNeverPrinted(t *testing.T) {
	dir := Dir(t.TempDir(), fleetID)
	g := Grant{Host: hostID, Fleet: fleetID, Name: "laptop", CookieName: "hand_runner_" + fleetID, CookieValue: "1." + secret, Version: "v1"}
	if err := WriteGrant(dir, g); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, grantFile))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", st.Mode().Perm())
	}
	back, ok, err := ReadGrant(dir)
	if err != nil || !ok || back.CookieValue != g.CookieValue {
		t.Fatalf("read = %v %v %v", ok, err, back.Name)
	}
	for _, s := range []string{back.String(), fmt.Sprint(back), fmt.Sprintf("%+v|%#v|%v", back, back, &back)} {
		if strings.Contains(s, secret) {
			t.Fatalf("a grant printed its cookie: %q", s)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".grant-") {
			t.Fatalf("temp file left: %s", e.Name())
		}
	}
}

func TestAHostThatChangedIsRefusedAndTheSameHostIsNot(t *testing.T) {
	dir := Dir(t.TempDir(), fleetID)
	if err := CheckHost(dir, hostID); err != nil {
		t.Fatalf("no grant yet: %v", err)
	}
	if err := WriteGrant(dir, Grant{Host: hostID, Fleet: fleetID}); err != nil {
		t.Fatal(err)
	}
	if err := CheckHost(dir, hostID); err != nil {
		t.Fatalf("same host: %v", err)
	}
	if err := CheckHost(dir, otherID); !errors.Is(err, ErrHostChanged) {
		t.Fatalf("another host = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, grantFile), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckHost(dir, hostID); err == nil || errors.Is(err, ErrHostChanged) || !strings.Contains(err.Error(), "no valid host id") {
		t.Fatalf("a grant with no host = %v", err)
	}
}

func joinRig(t *testing.T, h http.HandlerFunc) JoinOptions {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	l, err := ParseLink(link(t, "handboard://r#", hostID))
	if err != nil {
		t.Fatal(err)
	}
	return JoinOptions{
		Link: l, Name: "laptop", Version: "v1", Dir: Dir(t.TempDir(), fleetID),
		Dial: func(context.Context, remote.Link, string) (string, func(), error) {
			return strings.TrimPrefix(srv.URL, "http://"), func() {}, nil
		},
		Now: func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) },
	}
}

func answer(host string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"runner":"laptop","fleet":"` + fleetID + `","fleet_name":"Fleet","cookie_name":"hand_runner_` + fleetID + `","cookie_value":"1.` + secret + `","version":"` + host + `"}}`))
	}
}

func TestJoinKeepsTheGrantAndRefusesAnotherHostAfterwards(t *testing.T) {
	var path, body string
	o := joinRig(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		b := make([]byte, 512)
		n, _ := r.Body.Read(b)
		body = string(b[:n])
		answer("v1")(w, r)
	})
	g, err := Join(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/"+fleetID+"/api/v1/runner/pair" || !strings.Contains(body, `"code":"2345678ABC"`) || !strings.Contains(body, `"version":"v1"`) {
		t.Fatalf("request = %s %s", path, body)
	}
	if got, ok, _ := ReadGrant(o.Dir); !ok || got.CookieValue != g.CookieValue || got.Host != hostID {
		t.Fatalf("kept grant = %v", ok)
	}
	o.Link.Host = otherID
	if _, err := Join(context.Background(), o); !errors.Is(err, ErrHostChanged) {
		t.Fatalf("second host = %v", err)
	}
}

func TestJoinSaysNeedsUpdateWhenEitherSideIsOlder(t *testing.T) {
	o := joinRig(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"code":"needs_update","message":"the host runs hand v2"}}`))
	})
	_, err := Join(context.Background(), o)
	var nu *NeedsUpdateError
	if !errors.As(err, &nu) || !strings.HasPrefix(err.Error(), "needs update") {
		t.Fatalf("err = %v", err)
	}
	if _, ok, _ := ReadGrant(o.Dir); ok {
		t.Fatal("a grant was kept")
	}
	o = joinRig(t, answer("v2"))
	if _, err := Join(context.Background(), o); !errors.As(err, &nu) {
		t.Fatalf("answer from another version = %v", err)
	}
	if _, ok, _ := ReadGrant(o.Dir); ok {
		t.Fatal("a grant was kept after a version mismatch")
	}
}

func TestJoinMapsEachRefusalToASentenceAndKeepsNothing(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
		want   string
	}{
		{403, "code_used", "used already"},
		{403, "code_expired", "expired"},
		{403, "codes_cancelled", "cancelled every code"},
		{403, "wrong_kind", "another kind"},
		{403, "wrong_code", "does not know"},
		{429, "", "Too many"},
		{500, "", "(500)"},
	} {
		t.Run(tc.code+tc.want, func(t *testing.T) {
			o := joinRig(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":{"code":"` + tc.code + `","message":"x"}}`))
			})
			_, err := Join(context.Background(), o)
			var re *RefusedError
			if !errors.As(err, &re) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v", err)
			}
			if _, ok, _ := ReadGrant(o.Dir); ok {
				t.Fatal("a grant was kept")
			}
		})
	}
}

func TestJoinRefusesAnAnswerThatIsNotThisRunnersPairing(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"other fleet": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"runner":"laptop","fleet":"f999999999999","cookie_name":"hand_runner_f999999999999","cookie_value":"1.` + secret + `","version":"v1"}}`))
		},
		"phone cookie": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"runner":"laptop","fleet":"` + fleetID + `","cookie_name":"hand_phone_` + fleetID + `","cookie_value":"1.` + secret + `","version":"v1"}}`))
		},
		"bad cookie value": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"runner":"laptop","fleet":"` + fleetID + `","cookie_name":"hand_runner_` + fleetID + `","cookie_value":"x","version":"v1"}}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := joinRig(t, h)
			if _, err := Join(context.Background(), o); err == nil || !strings.Contains(err.Error(), "hand update") {
				t.Fatalf("err = %v", err)
			}
			if _, ok, _ := ReadGrant(o.Dir); ok {
				t.Fatal("a grant was kept")
			}
		})
	}
}
