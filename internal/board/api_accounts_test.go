package board_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/budget"
	"github.com/atqamz/hand/internal/state"
)

type accountsRig struct {
	fx   *fixture
	root string
}

func (r accountsRig) write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, file), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r accountsRig) read(t *testing.T, file string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.root, file))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(raw)
}

func (r accountsRig) used(t *testing.T, account string, used float64) {
	t.Helper()
	if err := budget.Record(r.root, account, "s-"+account, budget.Reading{Used: used, Reset: frozen.Add(110 * time.Hour)}, frozen); err != nil {
		t.Fatal(err)
	}
}

func accountsFixture(t *testing.T, listed ...string) (accountsRig, http.Handler) {
	t.Helper()
	r := accountsRig{fx: apiFixture(t, func() time.Time { return frozen }), root: t.TempDir()}
	r.fx.options.Harness.Getenv = func(k string) string {
		switch k {
		case "SECONDHAND_HOME", "HOME", "USERPROFILE":
			return r.root
		}
		return ""
	}
	folders := map[string]string{}
	for _, name := range listed {
		folders[name] = filepath.Join(r.root, name)
	}
	raw, err := json.Marshal(map[string]any{"claude": folders})
	if err != nil {
		t.Fatal(err)
	}
	r.write(t, "accounts.json", string(raw))
	return r, r.fx.handler()
}

func TestAPIStatusListsTheShares(t *testing.T) {
	r, h := accountsFixture(t, "studio", "side")
	status := func() (string, board.APIStatus) {
		t.Helper()
		nextTick()
		env, got := apiInto[board.APIStatus](t, h, "/api/v1/status")
		return env.Cursor, got
	}
	cursor, got := status()
	if got.Shares == nil || len(got.Shares) != 0 || got.ShareFault != "" {
		t.Fatalf("no share set = %+v %q", got.Shares, got.ShareFault)
	}
	r.write(t, "budget.json", `{"claude":{"studio":20,"side":20,"gone":20}}`)
	r.used(t, "studio", 61)
	next, got := status()
	if next == cursor || len(got.Shares) != 2 {
		t.Fatalf("shares = %+v, cursor moved %t", got.Shares, next != cursor)
	}
	i := slices.IndexFunc(got.Shares, func(s board.APIShare) bool { return s.Account == "studio" })
	held, unread := got.Shares[i], got.Shares[1-i]
	if !held.Known || !held.Held || held.Used != 61 || held.Open >= 61 || held.Opens == "" || held.Stopped == nil || len(held.Stopped) != 0 {
		t.Fatalf("held = %+v", held)
	}
	if unread.Account != "side" || unread.Known || unread.Held || unread.Opens != "" {
		t.Fatalf("without a reading = %+v", unread)
	}
	ctx := t.Context()
	spareOf := func(set string, sideUsed float64) string {
		t.Helper()
		if _, err := r.fx.st.SetAccountSpare(ctx, "claude", set); err != nil {
			t.Fatal(err)
		}
		r.used(t, "side", sideUsed)
		_, got := status()
		return got.Shares[i].Spare + got.Shares[1-i].Spare
	}
	if _, err := r.fx.st.SetAccountDefault(ctx, "", "claude", "studio"); err != nil {
		t.Fatal(err)
	}
	if off, on, held, off2 := spareOf("", 1), spareOf("side", 1), spareOf("side", 61), spareOf("", 61); off+held+off2 != "" || on != "side" {
		t.Fatalf("the spare of the held account: off %q, on %q, held %q, off again %q", off, on, held, off2)
	}
	r.write(t, "budget.json", `{"claude":{"studio":20}}`)
	for _, week := range []struct {
		used  float64
		reset time.Duration
		want  string
	}{{99, 110 * time.Hour, "side"}, {100, 110 * time.Hour, ""}, {100, -time.Hour, "side"}} {
		if _, err := r.fx.st.SetAccountSpare(ctx, "claude", "side"); err != nil {
			t.Fatal(err)
		}
		if err := budget.Record(r.root, "side", "s-side", budget.Reading{Used: week.used, Reset: frozen.Add(week.reset)}, frozen); err != nil {
			t.Fatal(err)
		}
		if _, got := status(); len(got.Shares) != 1 || got.Shares[0].Spare != week.want {
			t.Fatalf("a spare without a share at %v%% of its week: %+v, want spare %q", week.used, got.Shares, week.want)
		}
	}
	r.write(t, "budget.json", `{"claude":{"studio":20,"side":20,"gone":20}}`)
	task, err := r.fx.st.AddTask(ctx, "hand", "Fix login", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	if err := r.fx.st.NoteHeldStart(ctx, task.ID, "claude", "studio"); err != nil {
		t.Fatal(err)
	}
	if _, got = status(); !slices.Equal(got.Shares[i].Stopped, []string{state.TaskRef(task.ID)}) || len(got.Shares[1-i].Stopped) != 0 || len(got.Limits) != 0 {
		t.Fatalf("waiting = %+v, limits %+v", got.Shares, got.Limits)
	}
	if _, err := r.fx.st.Transition(ctx, task.ID, state.StatusDone); err != nil {
		t.Fatal(err)
	}
	if _, got = status(); len(got.Shares[i].Stopped) != 0 {
		t.Fatalf("a finished task still waits: %+v", got.Shares[i])
	}
	accounts := r.read(t, "accounts.json")
	r.write(t, "accounts.json", `{"claude":`)
	if _, got = status(); len(got.Shares) != 0 || !strings.HasPrefix(got.ShareFault, "accounts.json: ") {
		t.Fatalf("a fault of the accounts = %+v %q", got.Shares, got.ShareFault)
	}
	r.write(t, "accounts.json", accounts)
	r.write(t, "budget.json", `{"claude":{"studio":200}}`)
	if _, got = status(); len(got.Shares) != 0 || !strings.HasPrefix(got.ShareFault, "budget.json: ") || !strings.Contains(got.ShareFault, "at most 100") {
		t.Fatalf("a fault = %+v %q", got.Shares, got.ShareFault)
	}
}

func accountNames(d board.APIAccounts) string {
	var out []string
	for _, a := range d.Accounts {
		name := a.Name
		if a.Unlisted {
			name += "?"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

func TestAPIAccountsSetsAShareAndTheSpare(t *testing.T) {
	r, h := accountsFixture(t, "studio", "side")
	if _, err := r.fx.st.SetAccountDefault(t.Context(), "", "claude", "studio"); err != nil {
		t.Fatal(err)
	}
	r.write(t, "budget.json", `{"claude":{"gone":5}}`)
	env, got := apiInto[board.APIAccounts](t, h, "/api/v1/accounts")
	if accountNames(got) != "default side studio gone?" || got.Own != "studio" || got.Spare != "" || got.Problem != "" || (got.Note != "") != (runtime.GOOS == "windows") {
		t.Fatalf("accounts = %+v", got)
	}
	if rec := request(h, "GET", "/api/v1/accounts?since="+url.QueryEscape(env.Cursor), nil, true); rec.Code != http.StatusNotModified {
		t.Fatalf("an unchanged read with its own cursor = %d", rec.Code)
	}
	for _, c := range []struct {
		path, body, receipt string
		daily               float64
		spare               string
	}{
		{"share", `{"harness":"claude","account":"studio","daily":12.5}`, "claude (studio) opens 12.5% of its week each workday", 12.5, ""},
		{"share", `{"harness":"claude","account":"studio","daily":100}`, "claude (studio) opens 100% of its week each workday", 100, ""},
		{"spare", `{"harness":"claude","account":"side"}`, "The spare account of this fleet is claude (side)", 100, "side"},
		{"share", `{"harness":"claude","account":"studio","off":true}`, "claude (studio) has no share now", 0, "side"},
		{"spare", `{"harness":"claude","account":""}`, "The spare account of this fleet is off", 0, ""},
	} {
		env, got := apiBody[board.APIAccounts](t, apiPostRaw(t, h, "/api/v1/accounts/"+c.path, c.body, token, true))
		spare, err := r.fx.st.AccountSpare(t.Context(), "claude")
		if err != nil {
			t.Fatal(err)
		}
		entries, err := budget.Load(r.fx.options.Harness.Getenv)
		if err != nil {
			t.Fatal(err)
		}
		kept, _ := budget.Find(entries, "claude", "studio")
		if env.Receipt != c.receipt || got.Accounts[2].Daily != c.daily || kept.Daily != c.daily || got.Spare != c.spare || spare != c.spare {
			t.Fatalf("%s = %q, %+v, file %v, spare %q", c.body, env.Receipt, got, kept, spare)
		}
	}
	if text := r.read(t, "budget.json"); !strings.Contains(text, `"gone": 5`) {
		t.Fatalf("the share of another account went: %s", text)
	}
}

func TestAPIAccountsRefusesWhatTheCommandRefusesAndChangesNothing(t *testing.T) {
	const fine = `{"claude":{"side":20}}`
	for _, c := range []struct {
		name, path, body, budget, accounts string
		code                               int
		want                               string
	}{
		{"zero", "share", `{"harness":"claude","account":"side","daily":0}`, fine, "", 400, "above 0 and at most 100"},
		{"below zero", "share", `{"harness":"claude","account":"side","daily":-1}`, fine, "", 400, "above 0 and at most 100"},
		{"over 100", "share", `{"harness":"claude","account":"side","daily":100.5}`, fine, "", 400, "above 0 and at most 100"},
		{"not a number", "share", `{"harness":"claude","account":"side","daily":"20"}`, fine, "", 400, "send one JSON object"},
		{"a number and off", "share", `{"harness":"claude","account":"side","daily":20,"off":true}`, fine, "", 400, "send one JSON object"},
		{"no account", "share", `{"harness":"claude","daily":20}`, fine, "", 400, "send one JSON object"},
		{"an unlisted account", "share", `{"harness":"claude","account":"gone","daily":20}`, fine, "", 404, `accounts.json has no claude account "gone"`},
		{"another harness", "share", `{"harness":"codex","account":"default","daily":20}`, fine, "", 400, "only claude accounts do"},
		{"another harness off", "share", `{"harness":"codex","account":"default","off":true}`, fine, "", 400, "only claude accounts do"},
		{"a share over a fault", "share", `{"harness":"claude","account":"side","daily":20}`, `{"claude":{"side":"x"}}`, "", 400, "budget.json: claude side wants a number"},
		{"off over a fault", "share", `{"harness":"claude","account":"side","off":true}`, `{"claude":`, "", 400, "budget.json: not JSON"},
		{"the own account as the spare", "spare", `{"harness":"claude","account":"studio"}`, fine, "", 400, "is the fleet's own account"},
		{"an unlisted spare", "spare", `{"harness":"claude","account":"gone"}`, fine, "", 404, `accounts.json has no claude account "gone"`},
		{"a spare without the field", "spare", `{"harness":"claude"}`, fine, "", 400, "send one JSON object"},
		{"a spare over a fault of the accounts", "spare", `{"harness":"claude","account":"side"}`, fine, `{"claude":`, 400, "accounts.json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, h := accountsFixture(t, "studio", "side")
			if _, err := r.fx.st.SetAccountDefault(t.Context(), "", "claude", "studio"); err != nil {
				t.Fatal(err)
			}
			r.write(t, "budget.json", c.budget)
			if c.accounts != "" {
				r.write(t, "accounts.json", c.accounts)
			}
			e := testAPIError(t, apiPostRaw(t, h, "/api/v1/accounts/"+c.path, c.body, token, true), c.code, map[int]string{400: "bad_request", 404: "not_found"}[c.code])
			if !strings.Contains(e.Message, c.want) || strings.Contains(e.Message, r.root) || strings.HasPrefix(e.Message, "invalid") {
				t.Errorf("message = %q, want %q", e.Message, c.want)
			}
			if got := r.read(t, "budget.json"); got != c.budget {
				t.Errorf("budget.json = %s", got)
			}
			if spare, err := r.fx.st.AccountSpare(t.Context(), "claude"); err != nil || spare != "" {
				t.Errorf("spare = %q, %v", spare, err)
			}
			_, got := apiInto[board.APIAccounts](t, h, "/api/v1/accounts")
			if faulty := c.budget != fine || c.accounts != ""; faulty != (got.Problem != "") || faulty && !strings.Contains(e.Message, got.Problem) {
				t.Errorf("problem = %q beside %q", got.Problem, e.Message)
			}
		})
	}
}

func TestAPIAccountsOnlyTheHostChangesThem(t *testing.T) {
	r, h := accountsFixture(t, "side")
	const share, spare = `{"harness":"claude","account":"side","daily":20}`, `{"harness":"claude","account":"side"}`
	for path, body := range map[string]string{"share": share, "spare": spare} {
		testAPIError(t, apiPostRaw(t, h, "/api/v1/accounts/"+path, body, "", true), http.StatusForbidden, "csrf_required")
		testAPIError(t, apiPostRaw(t, h, "/api/v1/accounts/"+path, body, token, false), http.StatusUnauthorized, "unauthorized")
	}
	r.fx.options.Control = nil
	for path, body := range map[string]string{"share": share, "spare": spare} {
		testAPIError(t, apiPostRaw(t, r.fx.handler(), "/api/v1/accounts/"+path, body, token, true), http.StatusForbidden, "forbidden")
	}
	if text := r.read(t, "budget.json"); text != "" {
		t.Fatalf("a refused write made the file: %s", text)
	}
	p := newPeerRig(t, "alpha")
	f, c := p.fleets[0], p.as(peerA)
	phone := p.mustPair(c, f)
	if rep := p.apiGet(c, f, "accounts", nil, phone); rep.Code != http.StatusOK {
		t.Fatalf("a phone's read = %d:\n%s", rep.Code, rep.Body)
	}
	csrf := p.csrfOf(c, f, phone)
	for path, body := range map[string]string{"share": share, "spare": spare} {
		if rep := p.post(c, f, "accounts/"+path, body, csrf, phone); rep.Code != http.StatusForbidden || !strings.Contains(rep.Body, "a paired Companion cannot change a share or the spare account") {
			t.Errorf("a phone's %s = %d:\n%s", path, rep.Code, rep.Body)
		}
	}
}

func TestAPIAccountFillPreviewsAndWritesOnlyWithApply(t *testing.T) {
	r, h := accountsFixture(t, "side")
	folder, own := filepath.Join(r.root, "side"), filepath.Join(r.root, ".claude")
	for _, dir := range []string{folder, own} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	r.write(t, filepath.Join(".claude", "CLAUDE.md"), "mine")
	r.write(t, filepath.Join(".claude", "settings.json"), `{"env": {"TOKEN": "made-up-env-value"},
		"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "say \u001b[31m made-up-env-value"}]}]}}`)
	lacking := func() []string {
		t.Helper()
		_, got := apiInto[board.APILogins](t, h, "/api/v1/accounts/logins")
		i := slices.IndexFunc(got.Accounts, func(a board.APILogin) bool { return a.Name == "side" })
		if i < 0 {
			t.Fatalf("logins = %+v", got.Accounts)
		}
		return got.Accounts[i].Lacks
	}
	if got := lacking(); !slices.Equal(got, []string{"instructions", "hooks"}) {
		t.Fatalf("lacks = %q", got)
	}
	fill := func(body string) (string, board.APIFill) {
		t.Helper()
		rec := apiPostRaw(t, h, "/api/v1/accounts/fill", body, token, true)
		for _, secret := range []string{"made-up-env-value", `\u001b`} {
			if strings.Contains(rec.Body.String(), secret) {
				t.Errorf("the answer holds %q: %s", secret, rec.Body)
			}
		}
		_, got := apiBody[board.APIFill](t, rec)
		return rec.Header().Get("X-Hand-Receipt"), got
	}
	const plan, apply = `{"harness":"claude","account":"side"}`, `{"harness":"claude","account":"side","apply":true}`
	receipt, got := fill(plan)
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 0 {
		t.Fatalf("the preview wrote %v, %v", entries, err)
	}
	if got.Status != "planned" || receipt != "" || len(got.Files) != 2 || len(got.Hooks) != 1 || !slices.Equal(got.LeftOut, []string{"env.TOKEN"}) {
		t.Fatalf("preview = %q %+v", receipt, got)
	}
	if receipt, got := fill(apply); got.Status != "filled" || !strings.Contains(receipt, "restart") || got.Hooks[0].State != "made" {
		t.Fatalf("apply = %q %+v", receipt, got)
	}
	if r.read(t, filepath.Join("side", "CLAUDE.md")) == "" {
		t.Fatal("nothing was written")
	}
	if _, got := fill(apply); got.Status != "nothing to add" {
		t.Fatalf("second apply = %+v", got)
	}
	if got := lacking(); got != nil {
		t.Fatalf("lacks after = %q", got)
	}
	for body, code := range map[string]int{
		`{"harness":"claude","account":"default","apply":true}`:   http.StatusBadRequest,
		`{"harness":"claude","account":"side","machine":"attic"}`: http.StatusBadRequest,
		`{"harness":"claude","account":"nobody","apply":true}`:    http.StatusNotFound,
		`{"harness":"codex","account":"side","apply":true}`:       http.StatusNotFound,
	} {
		if rec := apiPostRaw(t, h, "/api/v1/accounts/fill", body, token, true); rec.Code != code {
			t.Errorf("fill %s = %d: %s", body, rec.Code, rec.Body)
		}
	}
	testAPIError(t, apiPostRaw(t, h, "/api/v1/accounts/fill", apply, "", true), http.StatusForbidden, "csrf_required")
}
