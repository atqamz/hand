package desktop_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func (f *fixture) Fill(ctx context.Context, id, harness, account string, apply bool) (desktop.Fill, error) {
	f.note("logins:fill")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.li.fills = append(f.li.fills, fmt.Sprintf("%s %s %t", harness, account, apply))
	out := f.li.plan
	if !apply || f.li.fillErr != nil {
		return out, f.li.fillErr
	}
	if f.li.status != "" {
		out.Status, out.Warn = f.li.status, "made up: rules could not be linked"
		return out, nil
	}
	out.Status, out.Receipt = "filled", "made up receipt"
	f.li.data = madeUpCopy(f.li.data)
	for i, l := range f.li.data.Accounts {
		if l.Harness == harness && l.Name == account {
			f.li.data.Accounts[i].Lacks = nil
		}
	}
	return out, nil
}

const (
	reviewStudio  = "Review what claude (studio) lacks"
	fillOfStudio  = "Fill claude (studio) from your own folder"
	longCommand   = "/made/up/hooks/check-the-command-before-it-runs.sh --with-a-long-option=and-a-value-that-does-not-fit-in-a-narrow-window --log /made/up/logs/hooks.log"
	maskedHook    = "NOTIFY_KEY=*** /made/up/hooks/notify.sh\x1b[31m"
	madeUpLacking = "Lacks instructions, hooks of your own folder."
)

func madeUpPlan() desktop.Fill {
	return desktop.Fill{
		Status: "planned", Folder: "/made/up/accounts/claude-studio", From: "/made/up/own",
		Files: []desktop.FillFile{
			{File: "CLAUDE.md", From: "CLAUDE.md", State: "new"},
			{File: "rules", From: "rules", State: "new"},
			{File: "skills/notes", From: "skills/notes", State: "kept"},
		},
		Deny:        []desktop.FillRule{{Rule: "Read(~/made-up-secrets/**)", State: "new"}},
		Ask:         []desktop.FillRule{{Rule: "Bash(git push:*)", State: "kept"}},
		Hooks:       []desktop.FillHook{{Event: "PreToolUse", Matcher: "Bash", Command: longCommand, State: "new"}, {Event: "Stop", Command: maskedHook, State: "new"}},
		Attribution: &desktop.FillRule{Rule: "made up: no trailer", State: "new"},
		LeftOut:     []string{"env.MADE_UP_TOKEN", "apiKeyHelper"},
	}
}

func fillFixture(t *testing.T) *fixture {
	t.Helper()
	f := signInFixture(t)
	f.features = append(f.features, "account_fill")
	f.li.data.Accounts[2].Lacks = []string{"instructions", "hooks"}
	f.li.plan = madeUpPlan()
	return f
}

func wantFills(t *testing.T, f *fixture, want ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.li.fills, want) {
		t.Errorf("fills %q, want %q", f.li.fills, want)
	}
}

func TestTheFillShowsEveryEntryBeforeTheYes(t *testing.T) {
	f := fillFixture(t)
	_, tt := loginsPage(t, f)
	mustText(t, tt, madeUpLacking)
	step(t, tt, reviewStudio)
	tt.Frame()
	mustFocus(t, tt, "Close")
	mustText(t, tt, fillOfStudio,
		"Hand writes only what is marked new, into /made/up/accounts/claude-studio, from /made/up/own. Nothing that is there is overwritten or removed.",
		"CLAUDE.md, from your CLAUDE.md · new", "rules, from your rules · new", "skills/notes, from your skills/notes · already there",
		"Deny rules", "Read(~/made-up-secrets/**) · new", "Ask rules", "Bash(git push:*) · already there",
		"PreToolUse, matcher Bash · new", longCommand, "Stop, no matcher · new", "NOTIFY_KEY=*** /made/up/hooks/notify.shU+001B[31m",
		"Attribution", "made up: no trailer · new", "Stays behind: env.MADE_UP_TOKEN, apiKeyHelper. Hand never copies or shows their values.")
	mustNotText(t, tt, madeUpLacking)
	press(tt, ui.KeyEnter)
	tt.Frame()
	mustNotText(t, tt, fillOfStudio)
	mustFocus(t, tt, reviewStudio)
	wantFills(t, f, "claude studio false")
}

func TestTheFillWritesOnlyAfterTheYes(t *testing.T) {
	nothing := madeUpPlan()
	nothing.Status = "nothing to add"
	reasons := desktop.Fill{Status: "planned", Files: []desktop.FillFile{
		{File: "CLAUDE.md", From: "CLAUDE.md", State: "new", Why: "made up: one line"},
		{File: "AGENTS.override.md", From: "AGENTS.override.md", State: "kept", Why: "made up: the other file is read"},
	}}
	linked := desktop.Fill{Status: "nothing to add",
		Files: []desktop.FillFile{{File: "settings.json", From: "settings.json", State: "left", Why: "made up: it is a link"}},
		Deny:  []desktop.FillRule{{Rule: "Read(~/made-up-secrets/**)", State: "left"}},
	}
	for _, c := range []struct {
		name  string
		given func(*fixture)
		do    func(*testing.T, *ui.Tester)
		fills []string
		shows []string
		gone  []string
	}{
		{"fill by keyboard", nil, func(t *testing.T, tt *ui.Tester) {
			tt.Key(ui.Shift, ui.KeyTab)
			tt.Frame()
			mustFocus(t, tt, "Fill")
			press(tt, ui.KeyEnter)
		}, []string{"claude studio false", "claude studio true"}, []string{"made up receipt"}, []string{fillOfStudio, madeUpLacking, reviewStudio}},
		{"partly filled keeps the plan", func(f *fixture) { f.li.status = "partly filled" }, func(t *testing.T, tt *ui.Tester) { step(t, tt, "Fill") },
			[]string{"claude studio false", "claude studio true"}, []string{fillOfStudio, "made up: rules could not be linked", "Fill", "Close"}, nil},
		{"a fill that made nothing keeps the plan", func(f *fixture) { f.li.status = "not filled" }, func(t *testing.T, tt *ui.Tester) { step(t, tt, "Fill") },
			[]string{"claude studio false", "claude studio true"}, []string{fillOfStudio, "made up: rules could not be linked", "Fill", "Close"}, nil},
		{"a row says why", func(f *fixture) { f.li.plan = reasons }, func(*testing.T, *ui.Tester) {}, []string{"claude studio false"},
			[]string{"CLAUDE.md, from your CLAUDE.md · new (made up: one line)", "AGENTS.override.md, from your AGENTS.override.md · left as it is: made up: the other file is read"}, nil},
		{"a linked settings file shows what stays out", func(f *fixture) { f.li.plan = linked }, func(*testing.T, *ui.Tester) {}, []string{"claude studio false"},
			[]string{"There is nothing to add.", "settings.json, from your settings.json · missing, not written (made up: it is a link)", "Read(~/made-up-secrets/**) · missing, not written"}, nil},
		{"nothing to add", func(f *fixture) { f.li.plan = nothing }, func(*testing.T, *ui.Tester) {},
			[]string{"claude studio false"}, []string{"There is nothing to add.", "Close"}, []string{"Files and links"}},
		{"a refused read", func(f *fixture) { f.li.fillErr = madeUpRefusal }, func(t *testing.T, tt *ui.Tester) { step(t, tt, "Fill") },
			[]string{"claude studio false"}, []string{"Hand could not read what is missing: " + madeUpRefusal.Error()}, []string{"Files and links"}},
		{"an older board", func(f *fixture) {
			f.features = slices.DeleteFunc(f.features, func(s string) bool { return s == "account_fill" })
		}, nil, nil, []string{listOfLogins}, []string{madeUpLacking, reviewStudio}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := fillFixture(t)
			if c.given != nil {
				c.given(f)
			}
			_, tt := loginsPage(t, f)
			if c.do != nil {
				step(t, tt, reviewStudio)
				tt.Frame()
				c.do(t, tt)
				tt.Frame()
				tt.Frame()
			}
			wantFills(t, f, c.fills...)
			mustText(t, tt, c.shows...)
			for _, s := range c.gone {
				mustNotText(t, tt, s)
			}
		})
	}
}

func TestTheClientSendsAFillAndAPairedOneNeverDoes(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/proof") {
			proof(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/session") {
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`"},"data":{"csrf":"made-up-csrf"}}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, strings.TrimSpace(r.Method+" "+strings.TrimPrefix(r.URL.Path, "/"+fleetID+"/api/v1")+" "+string(body)))
		io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`"},"receipt":"made up receipt","warn":"made up warning","data":{"status":"planned","hooks":[{"event":"Stop","command":"true","state":"new"}],"left_out":["env.X"]}}`)
	}))
	defer srv.Close()
	c := goldenClient(t, srv.URL)
	c.HTTP = &http.Client{Timeout: time.Minute}
	for _, apply := range []bool{false, true} {
		got, err := c.Fill(t.Context(), fleetID, "claude", "work", apply)
		if err != nil || got.Status != "planned" || len(got.Hooks) != 1 || !slices.Equal(got.LeftOut, []string{"env.X"}) || got.Receipt != "made up receipt" || got.Warn != "made up warning" {
			t.Fatalf("apply %t = %+v, %v", apply, got, err)
		}
	}
	want := []string{
		`POST /accounts/fill {"account":"work","apply":false,"harness":"claude"}`,
		`POST /accounts/fill {"account":"work","apply":true,"harness":"claude"}`,
	}
	c.Paired = true
	if _, err := c.Fill(t.Context(), fleetID, "claude", "work", false); err == nil || !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q; a paired client answered %v", sent, want, err)
	}
}

func TestScenesFill(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, s := range []struct {
			name          string
			width, height int
			open          func(*testing.T, *ui.Tester)
		}{
			{"255-accounts-fill-review-1100x760-", windowWidth, windowHeight, func(t *testing.T, tt *ui.Tester) { step(t, tt, reviewStudio) }},
			{"256-accounts-fill-long-720x700-", 720, 700, func(t *testing.T, tt *ui.Tester) { step(t, tt, "Review what claude ("+longLogin+") lacks") }},
		} {
			t.Run(s.name+theme(dark), func(t *testing.T) {
				f := fillFixture(t)
				if strings.HasPrefix(s.name, "256") {
					f.li.data.Accounts[2].Name = longLogin
					f.li.data.Accounts[2].Lacks = []string{"instructions", "rules", "skills", "deny", "hooks"}
				}
				app := newApp(t, f)
				tt := sized(t, app, s.width, s.height, dark)
				app.Show(desktop.AccountsScreen)
				tt.Frame()
				s.open(t, tt)
				tt.Frame()
				tt.Frame()
				shotSized(t, tt, s.name+theme(dark), s.width, s.height)
			})
		}
	}
}
