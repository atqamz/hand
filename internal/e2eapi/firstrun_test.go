package e2eapi_test

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func missing(h string) string {
	if h == "commandcode" && win {
		return "commandcode is unsupported on Windows"
	}
	return h + " not found on PATH"
}

func first(row map[string]string, keys ...string) string {
	for _, k := range keys {
		if v, ok := row[k]; ok {
			return v
		}
	}
	return ""
}

func column(rows []map[string]string, keys ...string) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, first(r, keys...))
	}
	return out
}

func checkRow(rows []map[string]string, name string) map[string]string {
	for _, r := range rows {
		if r["check"] == name {
			return r
		}
	}
	return nil
}

func TestFirstRun(t *testing.T) {
	enabled(t)
	candidate(t)
	srv := serve(t, enabled(t).dist, "")
	b := newBox(t, "first")
	var m made
	step := func(name string, fn func(*testing.T)) {
		t.Helper()
		if !t.Run(name, fn) {
			t.FailNow()
		}
	}
	step("cli", func(t *testing.T) { m = cliChecks(t, b) })
	step("board", func(t *testing.T) { boardChecks(t, b, m) })
	step("companion", func(t *testing.T) { companionChecks(t, b, m) })
	step("update", func(t *testing.T) { updateChecks(t, b, srv) })
}

func cliChecks(t *testing.T, b *box) made {
	v := toon(ok(t, b.hand(t, "version"), "hand version").out).fields
	equal(t, []string{v["version"], v["channel"], v["commit"], v["schema"], v["luvus"], v["iroh"]}, []string{version, "stable", commit(t), schema, luvusTested, irohVersion}, "hand version reports the candidate build")

	m := fixture(t, b)
	init := m.init.fields
	matches(t, init["id"], `^[0-9a-f]{13}$`, "hand init prints a fleet id")
	equal(t, init["created"], "true", "hand init created the fleet")
	matches(t, init["luvus"], `pinned`, "hand init pinned a Luvus")
	matches(t, init["luvus"], quote(luvusTested), "the pinned Luvus is the tested version")
	for _, f := range []string{"hand.db", "AGENTS.md", "routing.json", filepath.Join("memory", "operator.md")} {
		check(t, exists(filepath.Join(b.fleet, f)), "hand init wrote "+f)
	}
	again := toon(ok(t, b.hand(t, "init"), "a second hand init").out).fields
	equal(t, []string{again["created"], again["id"]}, []string{"false", init["id"]}, "a second hand init finds the same fleet")

	fleets := toon(ok(t, b.hand(t, "fleet", "list"), "hand fleet list").out).tables["fleets"]
	equal(t, [][]string{{fleets[0]["id"], fleets[0]["name"], fleets[0]["state"]}}, [][]string{{init["id"], "fleet", "ok"}}, "the fleet is registered and found")

	projects := toon(ok(t, b.hand(t, "project", "list"), "hand project list").out).tables["projects"]
	equal(t, column(projects, "name", "project"), []string{"alpha", "beta"}, "both projects are listed")
	tasks := toon(ok(t, b.hand(t, "task", "list", "--status", "all"), "hand task list").out).tables["tasks"]
	got := [][2]string{}
	for _, r := range tasks {
		got = append(got, [2]string{r["id"], r["title"]})
	}
	slices.SortFunc(got, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	equal(t, got, [][2]string{{"t1", "Fix the login redirect"}, {"t2", "Add a CSV export"}, {"t3", "Update the README"}}, "the three tasks are listed")
	ok(t, b.hand(t, "task", "add", "--parent", "t1", "alpha", "Fix the login redirect on Safari"), "hand task add --parent t1")
	nested := toon(ok(t, b.hand(t, "task", "list", "--status", "all"), "hand task list after nesting").out).tables["tasks"]
	equal(t, column(nested, "id"), []string{"t1", "t4", "t2", "t3"}, "hand task list puts a child under its parent")
	equal(t, column(nested, "parent"), []string{"", "t1", "", ""}, "hand task list names the parent of the child")
	flat := toon(ok(t, b.hand(t, "task", "list", "--flat", "--status", "all"), "hand task list --flat").out).tables["tasks"]
	check(t, !slices.ContainsFunc(flat, func(r map[string]string) bool { _, has := r["parent"]; return has }), "hand task list --flat has no parent column")
	shown := toon(ok(t, b.hand(t, "task", "show", "t1"), "hand task show t1").out)
	equal(t, []any{shown.fields["parent"], column(shown.tables["children"], "id")}, []any{"none", []string{"t4"}}, "hand task show lists the children")
	equal(t, toon(ok(t, b.hand(t, "task", "show", "t4"), "hand task show t4").out).fields["parent"], "t1", "hand task show names the parent")

	orient := ok(t, b.hand(t, "orient"), "hand orient")
	check(t, len(orient.out) < 6000, "hand orient stays under its byte budget ("+strconv.Itoa(len(orient.out))+" bytes)")
	matches(t, orient.out, `(?m)^tasks: inbox=3 active=1 done=0 abandoned=0$`, "hand orient counts the tasks")
	matches(t, orient.out, `(?m)^fleet: fleet \(`, "hand orient names the fleet")

	track := toon(ok(t, b.hand(t, "attempt", "track"), "hand attempt track exits 0 with no attempt").out).tables["track"]
	equal(t, len(track), 0, "hand attempt track prints an empty track table")
	equal(t, read(filepath.Join(b.fleet, "routing.json")), "{}\n", "hand init wrote an empty routing.json")

	models := toon(ok(t, b.hand(t, "models"), "hand models exits 0 with no harness installed").out)
	listed := [][2]string{}
	want := [][2]string{}
	for _, l := range models.tables["listings"] {
		listed = append(listed, [2]string{l["harness"], l["state"]})
	}
	for _, h := range harnesses {
		want = append(want, [2]string{h, missing(h)})
	}
	equal(t, listed, want, "hand models gives each harness a reason, not an error")
	check(t, slices.ContainsFunc(models.tables["models"], func(r map[string]string) bool { return r["harness"] == "claude" && r["source"] == "built-in" }), "hand models lists the built-in Claude models")
	check(t, !slices.ContainsFunc(models.tables["models"], func(r map[string]string) bool { return r["source"] == "discovered" }), "hand models discovers no model without a harness")

	doctor := b.hand(t, "doctor")
	ok(t, doctor, "hand doctor exits 0 with no harness installed and an empty routing.json")
	dd := toon(doctor.out)
	checks := dd.tables["checks"]
	state := func(name string) string {
		if r := checkRow(checks, name); r != nil {
			return r["state"]
		}
		return "(absent)"
	}
	for _, name := range []string{"luvus pin", "hand.version", "schema", "fleet", "routing.json", "memory", "project alpha", "project beta"} {
		equal(t, state(name), "ok", "hand doctor: "+name+" is ok")
	}
	for _, name := range harnesses {
		equal(t, state("signed in "+name), "(absent)", "hand doctor: there is no signed in row for "+name+" without it")
	}
	equal(t, state("mcp sets"), "info", "hand doctor: mcp sets is information only while the fleet has no set")
	equal(t, state("mcp secrets"), "(absent)", "hand doctor: there is no mcp secrets row without a set")
	for _, name := range []string{"update", "notify"} {
		equal(t, state(name), "(absent)", "hand doctor: there is no "+name+" row while nothing failed")
	}
	if !win {
		check(t, state("modes") == "ok" || state("modes") == "warn", "hand doctor: the mode check reports a state")
	}
	if state("modes") == "ok" {
		logins := filepath.Join(b.root, "accounts")
		if err := errors.Join(os.Mkdir(logins, 0o755), os.Chmod(logins, 0o755)); err != nil {
			t.Fatal(err)
		}
		open := b.hand(t, "doctor")
		if err := os.Remove(logins); err != nil {
			t.Fatal(err)
		}
		modes := checkRow(toon(open.out).tables["checks"], "modes")
		check(t, modes["state"] == "warn" && strings.Contains(modes["fix"], "chmod 700"), "hand doctor: the mode check warns when others can reach the logins of added accounts")
	}
	wantRuntime := "(absent)"
	if win {
		wantRuntime = "ok"
	}
	equal(t, state("visual c++ runtime"), wantRuntime, "hand doctor: the Visual C++ runtime row is Windows only")
	git := checkRow(checks, "git")
	wantGit := []string{"ok", ""}
	if win {
		wantGit = []string{"warn", "core.longpaths is off; run `git config --global core.longpaths true`"}
	}
	equal(t, []string{git["state"], git["fix"]}, wantGit, "hand doctor: git row")
	check(t, !slices.ContainsFunc(checks, func(r map[string]string) bool { return r["state"] == "fail" }), "hand doctor: no check fails")
	equal(t, state("harness"), "warn", "hand doctor: the harness row warns that none is installed")
	equal(t, dd.fields["server"], "not running", "hand doctor: the Luvus server is not running yet")
	equal(t, state("iroh"), "info", "hand doctor: iroh is information only while the Board runs without --iroh")
	matches(t, dd.fields["iroh"], `^`+quote(irohVersion)+` `, "hand doctor: the installed sidecar and its version are listed")
	equal(t, state("skills"), "ok", "hand doctor: skills is ok with no managed skill")
	check(t, state("desktop") == "ok" || state("desktop") == "info", "hand doctor: the desktop row is ok or information only")
	beta := filepath.Join(b.dir, "repo-beta")
	if err := os.Rename(beta, beta+"-moved"); err != nil {
		t.Fatal(err)
	}
	moved := b.hand(t, "doctor")
	if err := os.Rename(beta+"-moved", beta); err != nil {
		t.Fatal(err)
	}
	fails(t, moved, "hand doctor fails for a project whose folder is gone", 1)
	gone := checkRow(toon(moved.out).tables["checks"], "project beta")
	check(t, gone != nil && gone["state"] == "fail", "hand doctor: project beta fails while its folder is gone")
	return m
}

func assertHeaders(t *testing.T, r resp, msg string) {
	t.Helper()
	matches(t, r.header.Get("Content-Type"), `^application/json`, msg+": JSON")
	equal(t, r.header.Get("Cache-Control"), "no-store", msg+": no-store")
	matches(t, r.header.Get("Content-Security-Policy"), `default-src 'none'`, msg+": the strict CSP")
	equal(t, r.header.Get("X-Frame-Options"), "DENY", msg+": X-Frame-Options")
	check(t, r.header.Get("Referrer-Policy") != "", msg+": Referrer-Policy")
}

func dataOf(t *testing.T, r resp, msg string) any {
	t.Helper()
	if r.status != 200 {
		t.Fatalf("FAIL %s: status %d\n%s", msg, r.status, shorten(r.body))
	}
	t.Logf("ok - %s", msg)
	return at(parse(t, r.body), "data")
}

func refused(t *testing.T, r resp, status int, code, msg string) {
	t.Helper()
	gotStatus, gotCode := errorOf(t, r)
	equal(t, []any{gotStatus, gotCode, r.status}, []any{status, code, status}, msg)
}

func boardChecks(t *testing.T, b *box, m made) {
	fb := startBoard(t, b)
	id := fb.id
	equal(t, id, m.id, "the Board serves the fleet hand init named")
	equal(t, toon(b.hand(t, "open", "--print").out).fields["link"], "handboard://view/"+id+"/", "hand open --print prints the Desktop link, which holds no token")
	check(t, regexp.MustCompile(`^[0-9a-f]{48}$`).MatchString(fb.token), "the fleet token is 48 hex characters")
	addr, _ := b.read("board.addr")
	matches(t, strings.TrimSpace(addr), `^127\.0\.0\.1:[0-9]+$`, "board.addr names a loopback address")

	anon := newClient(fb.origin, nil)
	refused(t, anon.get(t, fb.api("/status")), 401, "unauthorized", "/api/v1/status refuses a request without a session")
	check(t, !strings.Contains(anon.get(t, fb.api("/tasks")).body, "Fix the login redirect"), "the refusal shows nothing of the fleet")
	wrong := newClient(fb.origin, nil)
	wrong.jar["hand_board_"+id] = strings.Repeat("0", 48)
	refused(t, wrong.get(t, fb.api("/status")), 401, "unauthorized", "a wrong session cookie is refused")

	nonce := "e2e-nonce-" + id
	proof := anon.get(t, "/"+id+"/proof?nonce="+nonce)
	equal(t, proof.status, 200, "the proof route answers without a cookie")
	check(t, strings.TrimSpace(proof.body) == hmacHex(fb.token, nonce), "the proof is the HMAC of the nonce keyed by the fleet token")

	host := fb.host()
	st := host.get(t, fb.api("/status"))
	data := dataOf(t, st, "/api/v1/status answers with the board session")
	assertHeaders(t, st, "/api/v1/status")
	env := parse(t, st.body)
	equal(t, []any{env["version"], at(env, "fleet.id")}, []any{float64(1), id}, "the API envelope names v1 and the fleet")
	cursor := str(env["cursor"])
	check(t, cursor != "" && cursor == st.header.Get("X-Hand-Cursor"), "the API response carries the same cursor header")
	check(t, at(data, "supervisor") != nil || at(data, "pill") != nil, "status carries the supervisor's state")
	limits, isList := at(data, "limits").([]any)
	check(t, isList && len(limits) == 0, "status carries an empty list of usage limits")
	shares, isList := at(data, "shares").([]any)
	check(t, isList && len(shares) == 0, "status carries an empty list of shares")
	equal(t, at(data, "screens_in_cursor"), true, "the status cursor covers worker screens")
	not := host.get(t, fb.api("/status?since="+cursor))
	equal(t, []any{not.status, not.body, not.header.Get("X-Hand-Cursor")}, []any{304, "", cursor}, "the same cursor is not modified")
	refused(t, host.get(t, fb.api("/status?since=junk")), 400, "bad_cursor", "a cursor the board did not issue is refused")

	dataOf(t, host.get(t, fb.api("/tasks?all=1")), "/api/v1/tasks")
	text := host.get(t, fb.api("/tasks?all=1")).body
	for _, title := range []string{"Fix the login redirect", "Add a CSV export", "Update the README"} {
		check(t, strings.Contains(text, title), "the task list holds "+strconv.Quote(title))
	}
	projects := host.get(t, fb.api("/projects")).body
	check(t, strings.Contains(projects, `"alpha"`) && strings.Contains(projects, `"beta"`), "the project list holds both projects")
	task := dataOf(t, host.get(t, fb.api("/task/t2")), "/api/v1/task/t2")
	equal(t, str(at(task, "task.title")), "Add a CSV export", "the task detail names the task")
	check(t, strings.Contains(host.get(t, fb.api("/task/t2")).body, "plans/csv-export.md"), "the task detail links the delivered plan")
	check(t, strings.Contains(host.get(t, fb.api("/task/t2")).body, "docs/export-notes.md"), "the task detail links the delivered file")
	decision := dataOf(t, host.get(t, fb.api("/decision/d1")), "/api/v1/decision/d1")
	check(t, strings.Contains(str(at(decision, "decision.question")), "Which delimiter should the CSV export use?"), "the decision detail holds the question")
	equal(t, len(list(at(decision, "options"))), 3, "the decision detail lists three options")
	refused(t, host.get(t, fb.api("/task/t999")), 404, "not_found", "an unknown task is 404")
	refused(t, host.get(t, fb.api("/nowhere")), 404, "not_found", "an unknown route is 404")

	session := dataOf(t, host.get(t, fb.api("/session")), "/api/v1/session")
	csrf := str(at(session, "csrf"))
	check(t, csrf == fb.token, "a host session's form token is the fleet token")
	refused(t, host.post(t, fb.api("/decision/d1/answer"), `{"choice":"1. Comma — what most tools expect"}`, ""), 403, "csrf_required", "an action without the form token is refused")
	refused(t, host.post(t, fb.api("/decision/d1/answer"), `{"choice":"x"}`, strings.Repeat("0", 48)), 403, "csrf_required", "an action with a wrong form token is refused")
	refused(t, host.post(t, fb.api("/status"), `{}`, csrf), 405, "method_not_allowed", "a POST outside the action paths is 405")
	equal(t, host.do(t, http.MethodDelete, fb.api("/status"), reqOpts{}).status, 405, "DELETE is 405")
	refused(t, anon.post(t, fb.api("/decision/d1/answer"), `{"choice":"x"}`, csrf), 401, "unauthorized", "an action without the session cookie is 401")
	answered := dataOf(t, host.post(t, fb.api("/decision/d1/answer"), `{"choice":"1. Comma — what most tools expect","note":"e2e"}`, csrf), "the host answers decision d1")
	equal(t, str(at(answered, "decision.answered_by")), "operator (desktop)", "the answer names the Desktop operator")
	refused(t, host.post(t, fb.api("/decision/d1/answer"), `{"choice":"1. Comma — what most tools expect"}`, csrf), 409, "conflict", "a second answer is a conflict")
	equal(t, toon(ok(t, b.hand(t, "decision", "show", "d1"), "hand decision show d1").out).fields["status"], "answered", "the CLI reads the API's answer")

	mcpDefault := func(d any, what string) string {
		s, isStr := at(d, "default").(string)
		check(t, isStr, what+": default is a string")
		return s
	}
	mcpData := dataOf(t, host.get(t, fb.api("/mcp")), "/api/v1/mcp answers with the board session")
	equal(t, mcpDefault(mcpData, "GET /mcp"), "", "a fresh fleet has no MCP default")
	equal(t, [2]int{len(list(at(mcpData, "sets"))), len(list(at(mcpData, "findings")))}, [2]int{0, 0}, "a fresh fleet lists no MCP set and no finding")
	services, isList := at(mcpData, "services").([]any)
	check(t, isList && len(services) == 0, "a fresh fleet lists no shared MCP service, as an empty list")
	planted := "gh" + "p_" + strings.Repeat("E2E", 12)
	command := "hand-e2e-command-that-no-answer-may-hold"
	mcpDir := filepath.Join(b.fleet, "mcp")
	check(t, os.MkdirAll(mcpDir, 0o700) == nil, "the fleet gets an mcp folder")
	check(t, os.WriteFile(filepath.Join(mcpDir, "web.json"), []byte(`{"mcpServers":{"s":{"command":"`+command+`","env":{"API_TOKEN":"`+planted+`"}}}}`), 0o600) == nil, "a set with a literal secret is written")
	check(t, os.WriteFile(filepath.Join(mcpDir, "bad.json"), []byte(`{"mcpServers": {"s": "`+planted+`"`), 0o600) == nil, "an invalid set is written")
	setsResp := host.get(t, fb.api("/mcp"))
	setsData := dataOf(t, setsResp, "/api/v1/mcp lists the sets")
	var gotSets []string
	for _, s := range list(at(setsData, "sets")) {
		gotSets = append(gotSets, str(at(s, "name"))+":"+str(at(s, "state")))
	}
	equal(t, gotSets, []string{"bad:invalid", "web:ok"}, "/api/v1/mcp lists each set with its state")
	var gotFindings []string
	for _, f := range list(at(setsData, "findings")) {
		gotFindings = append(gotFindings, str(at(f, "path")))
	}
	equal(t, gotFindings, []string{"web.s.env.API_TOKEN"}, "/api/v1/mcp names the path of a literal secret")
	check(t, !strings.Contains(setsResp.body, planted), "/api/v1/mcp holds no literal secret of a set file")
	check(t, !strings.Contains(setsResp.body, command), "/api/v1/mcp holds no command of a set file")
	mcpList := ok(t, b.hand(t, "mcp", "list"), "hand mcp list").out
	check(t, !strings.Contains(mcpList, planted) && len(toon(mcpList).tables["sets"]) == 2, "hand mcp list shows both sets and no value")
	check(t, os.RemoveAll(mcpDir) == nil, "the mcp folder is removed again")
	refused(t, host.post(t, fb.api("/mcp/default"), `{"set":"none"}`, ""), 403, "csrf_required", "an MCP default without the form token is refused")
	refused(t, anon.post(t, fb.api("/mcp/default"), `{"set":"none"}`, csrf), 401, "unauthorized", "an MCP default without the session cookie is 401")
	refused(t, host.post(t, fb.api("/mcp/default"), `{"set":"absent"}`, csrf), 400, "bad_request", "an MCP default naming a missing set is 400")
	equal(t, mcpDefault(dataOf(t, host.post(t, fb.api("/mcp/default"), `{"set":"none"}`, csrf), "the host sets the MCP default"), "POST set"), "none", "the API sets the fleet's MCP default")
	equal(t, toon(ok(t, b.hand(t, "mcp", "default"), "hand mcp default").out).fields["default"], "none", "the CLI reads the API's MCP default")
	equal(t, mcpDefault(dataOf(t, host.post(t, fb.api("/mcp/default"), `{"set":""}`, csrf), "the host clears the MCP default"), "POST clear"), "", "the API clears the fleet's MCP default")

	gc := dataOf(t, host.get(t, fb.api("/gc?older_than=30d")), "the host reads the old files")
	equal(t, []any{at(gc, "older_than"), at(gc, "total_files"), len(list(at(gc, "groups")))}, []any{"30d", float64(0), 0}, "a new fleet has no old files")
	check(t, str(at(gc, "digest")) != "", "the old files answer carries its digest")
	refused(t, host.get(t, fb.api("/gc?older_than=0d")), 400, "bad_request", "the old files refuse an age of 0 days")
	refused(t, host.post(t, fb.api("/gc"), `{"older_than":"30d","groups":["reports/t1"],"expect_files":0,"expect_bytes":0,"digest":"stale"}`, csrf), 409, "conflict", "a removal against a stale digest is refused")
	refused(t, host.post(t, fb.api("/gc"), `{"older_than":"30d","groups":[],"expect_files":0,"expect_bytes":0,"digest":"x"}`, csrf), 400, "bad_request", "a removal with no group is refused")

	metaData := dataOf(t, host.get(t, "/api/v1/meta"), "/api/v1/meta answers with the board session")
	refused(t, anon.get(t, "/api/v1/meta"), 401, "unauthorized", "/api/v1/meta refuses a request without a session")
	check(t, str(at(metaData, "version")) != "" && len(list(at(metaData, "features"))) > 0, "meta names the version and the features")
	check(t, slices.Contains(list(at(metaData, "features")), any("mcp")), "meta lists the mcp feature")
	check(t, slices.Contains(list(at(metaData, "features")), any("gc")), "meta lists the gc feature")
	check(t, slices.Contains(list(at(metaData, "features")), any("secrets")), "meta lists the secrets feature")
	check(t, slices.Contains(list(at(metaData, "features")), any("accounts")), "meta lists the accounts feature")
	accounts := dataOf(t, host.get(t, fb.api("/accounts")), "/api/v1/accounts answers with the board session")
	equal(t, []any{at(accounts, "own"), at(accounts, "spare"), len(list(at(accounts, "accounts")))}, []any{"default", "", 1}, "a fresh fleet has one account and no spare")
	refused(t, host.post(t, fb.api("/accounts/share"), `{"harness":"claude","account":"default","daily":101}`, csrf), 400, "bad_request", "a share above 100 is refused")
	refused(t, host.post(t, fb.api("/accounts/spare"), `{"harness":"claude","account":"absent"}`, csrf), 404, "not_found", "a spare that no file lists is refused")
	check(t, slices.Contains(list(at(metaData, "features")), any("account_logins")), "meta lists the account_logins feature")
	logins := dataOf(t, host.get(t, fb.api("/accounts/logins")), "/api/v1/accounts/logins answers with the board session")
	equal(t, []any{len(list(at(logins, "accounts"))), str(at(list(at(logins, "accounts"))[0], "state"))}, []any{2, "not checked"}, "a fresh computer has the default login of each harness")
	refused(t, anon.get(t, fb.api("/accounts/logins")), 401, "unauthorized", "/api/v1/accounts/logins refuses a request without a session")
	refused(t, host.post(t, fb.api("/accounts/add"), `{"harness":"claude","account":"../x"}`, csrf), 400, "bad_request", "an account name that is a path is refused")
	refused(t, host.post(t, fb.api("/accounts/remove"), `{"harness":"claude","account":"absent"}`, csrf), 404, "not_found", "the removal of an account that no file lists is refused")
	refused(t, host.post(t, fb.api("/accounts/default"), `{"harness":"claude","account":"default"}`, ""), 403, "csrf_required", "a choice without the form token is refused")
	check(t, slices.Contains(list(at(metaData, "features")), any("account_fill")), "meta lists the account_fill feature")
	refused(t, host.post(t, fb.api("/accounts/fill"), `{"harness":"claude","account":"absent"}`, csrf), 404, "not_found", "the fill of an account that no file lists is refused")
	refused(t, host.post(t, fb.api("/accounts/fill"), `{"harness":"claude","account":"default","apply":true}`, csrf), 400, "bad_request", "the default login is not filled")
	check(t, slices.Contains(list(at(metaData, "features")), any("runner_accounts")), "meta lists the runner_accounts feature")
	check(t, slices.Contains(list(at(metaData, "features")), any("runner_sign_in")), "meta lists the runner_sign_in feature")
	refused(t, host.post(t, fb.api("/accounts/check"), `{"machine":"absent"}`, csrf), 404, "not_found", "the accounts of a machine that is not paired are refused")
	signIn := dataOf(t, host.get(t, fb.api("/accounts/sign-in")), "/api/v1/accounts/sign-in answers with the board session")
	fields, _ := signIn.(obj)
	open, given := fields["sign_in"]
	check(t, given && open == nil, "no sign-in is open on a fresh computer, and sign_in says so as null")
	refused(t, anon.get(t, fb.api("/accounts/sign-in")), 401, "unauthorized", "/api/v1/accounts/sign-in refuses a request without a session")
	refused(t, host.post(t, fb.api("/accounts/sign-in"), `{"harness":"claude","account":"absent"}`, csrf), 404, "not_found", "the sign-in of an account that no file lists is refused")
	secrets := dataOf(t, host.get(t, fb.api("/secrets")), "/api/v1/secrets answers with the board session")
	kept, isList := at(secrets, "secrets").([]any)
	check(t, isList && len(kept) == 0, "a fresh fleet lists no secret, as an empty list")
	refused(t, anon.get(t, fb.api("/secrets")), 401, "unauthorized", "/api/v1/secrets refuses a request without a session")
	refused(t, host.post(t, fb.api("/secrets"), `{"name":"e2e","value":"made-up"}`, ""), 403, "csrf_required", "a new secret without the form token is refused")
	dataOf(t, host.get(t, "/api/v1/fleets"), "/api/v1/fleets answers with the board session")
	check(t, strings.Contains(host.get(t, "/api/v1/fleets").body, `"`+id+`"`), "the fleet list holds the fleet")
	check(t, !strings.Contains(anon.get(t, "/api/v1/fleets").body, id), "the fleet list names no fleet without a session")

	code, _, seen := host.stream(t, fb.api("/events"), 40*time.Second, func(s string) bool { return strings.Contains(s, "event: beat") })
	equal(t, code, 200, "/api/v1/events answers 200")
	matches(t, seen, `(?m)^event: hello$`, "the stream sends hello first")
	matches(t, seen, `(?m)^event: status$`, "the stream sends the status")
	matches(t, seen, `(?m)^event: timeline$`, "the stream sends the timeline")
	matches(t, seen, `(?m)^event: beat$`, "the stream sends a heartbeat when nothing else changed")
	refused(t, anon.get(t, fb.api("/events")), 401, "unauthorized", "the stream refuses a request without a session")

	file := dataOf(t, host.get(t, fb.api("/doc/docs/export-notes.md")), "the document endpoint serves a file inside the fleet folder")
	equal(t, []any{str(at(file, "kind")), str(at(file, "name"))}, []any{"markdown", "export-notes.md"}, "the document is Markdown")
	check(t, strings.HasPrefix(host.get(t, fb.api("/doc/docs/export-notes.md?raw")).body, "# Export notes"), "the raw file is served too")
	raw := host.get(t, fb.api("/doc/docs/export-notes.md?raw"))
	equal(t, raw.header.Get("X-Content-Type-Options"), "nosniff", "the raw file is served with nosniff")
	matches(t, raw.header.Get("Content-Security-Policy"), `default-src 'none'`, "the raw file is served with a locked policy")
	folder := dataOf(t, host.get(t, fb.api("/doc/docs")), "the document endpoint lists a folder")
	entries := []string{}
	for _, e := range list(at(folder, "entries")) {
		entries = append(entries, str(at(e, "name")))
	}
	equal(t, entries, []string{"nested", "export-notes.md"}, "the folder lists its entries, folders first")
	lines := dataOf(t, host.get(t, fb.api("/doc/docs/nested/log.txt?from=2&lines=1")), "the document endpoint reads a text file by line")
	equal(t, []any{list(at(lines, "lines")), at(lines, "next")}, []any{[]any{"line two"}, nil}, "the window holds the second line and reaches the end")
	for _, hidden := range []string{"hand.db", "board.token", "AGENTS.md", "luvus/note.txt", "locks/note.txt", "projects/note.txt", "backups/note.txt", "cache/note.txt", ".claude"} {
		r := host.get(t, fb.api("/doc/"+hidden))
		gotStatus, gotCode := errorOf(t, r)
		check(t, gotStatus == 403 && gotCode == "forbidden" && strings.Contains(r.body, "does not show Hand") && !strings.Contains(r.body, "SQLite format") && !strings.Contains(r.body, fb.token) && !strings.Contains(r.body, "inside "), "the document endpoint refuses "+hidden+" with the reason")
	}
	up := strings.Repeat("../", 40)
	upEncoded := strings.Repeat("%2e%2e/", 40)
	for name, climb := range map[string]string{
		"a climb inside the folder":          "/doc/docs/../hand.db",
		"an encoded climb inside the folder": "/doc/docs/%2e%2e/hand.db",
		"an encoded slash":                   "/doc/docs/..%2fhand.db",
		"a climb to a shown document":        "/doc/docs/nested/%2e%2e/export-notes.md",
		"a climb past the folder":            "/doc/" + up + "etc/hosts",
		"an encoded climb past the folder":   "/doc/" + upEncoded + "etc/hosts",
		"a climb from a folder past it":      "/doc/docs/" + upEncoded + "etc/hosts",
	} {
		r := host.get(t, fb.api(climb))
		for hop := 0; hop < 3 && r.status >= 300 && r.status < 400 && r.header.Get("Location") != ""; hop++ {
			r = host.get(t, strings.TrimPrefix(r.header.Get("Location"), fb.origin))
		}
		check(t, r.status != 200 && !strings.Contains(r.body, "SQLite format") && !strings.Contains(r.body, "localhost"), "the document endpoint serves nothing for "+name+" ("+strconv.Itoa(r.status)+")")
	}
	refused(t, anon.get(t, fb.api("/doc/docs/export-notes.md")), 401, "unauthorized", "the document endpoint refuses a request without a session")

	equal(t, toon(b.hand(t, "open", "--print", "--doc", "docs/export-notes.md").out).fields["link"], "handboard://view/"+id+"/doc/docs/export-notes.md", "hand open --print --doc links the Desktop document viewer")
	for _, no := range []string{"../hand.db", "/etc/hosts", "hand.db", "luvus/note.txt", "locks/note.txt", "projects/note.txt", "backups/note.txt", "cache/note.txt", ".claude"} {
		fails(t, b.hand(t, "open", "--print", "--doc", no), "hand open --doc refuses "+no, 2)
	}

	funnel := newClient(fb.origin, map[string]string{"Tailscale-Funnel-Request": "?1"})
	funnel.jar["hand_board_"+id] = fb.token
	refused(t, funnel.get(t, fb.api("/status")), 403, "forbidden", "a Tailscale Funnel request is refused, whatever its cookie")
	proxied := newClient(fb.origin, map[string]string{"X-Forwarded-For": "100.64.0.2", "X-Forwarded-Proto": "https"})
	proxied.jar["hand_board_"+id] = fb.token
	refused(t, proxied.get(t, fb.api("/status")), 403, "forbidden", "a proxied request is refused, whatever its cookie")
	refused(t, proxied.get(t, "/api/v1/fleets"), 403, "forbidden", "a proxied request is refused the fleet list")

	phone := dataOf(t, host.get(t, fb.api("/phone")), "the host reads the Companion state")
	check(t, at(phone, "iroh") == nil, "the Companion state has no iroh section while the Board runs without --iroh")
	equal(t, len(list(at(phone, "devices"))), 0, "no Companion is paired yet")
	refused(t, host.post(t, fb.api("/phone/app"), ``, csrf), 409, "conflict", "no app link is made while the sidecar is not ready")
	refused(t, host.post(t, fb.api("/phone/code"), `{"base":"`+fb.origin+`"}`, csrf), 404, "not_found", "the pairing code route is gone")
	refused(t, host.post(t, fb.api("/phone/app"), `{"fleets":["`+m.id+`x"]}`, csrf), 403, "forbidden", "a fleet the session does not prove is refused before anything is made")
	refused(t, anon.post(t, fb.api("/phone/app"), ``, csrf), 401, "unauthorized", "an app link is not made without the session")

	brief := filepath.Join(b.dir, "brief.md")
	write(t, brief, "Change the redirect so that people land on the home page after signing in.\n")
	ok(t, b.hand(t, "task", "start", "t1"), "hand task start t1")
	ok(t, b.handWith(t, handOpts{harness: stub(t, b), timeout: 3 * time.Minute}, "attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", brief, "t1"), "attempt start with a stand-in harness")
	t.Cleanup(func() { b.hand(t, "attempt", "stop", "a1") })
	watcher(t, b)
	asked := toon(ok(t, b.handWith(t, handOpts{input: "Which colour?\n\n1. red\n2. blue\n"}, "decision", "ask", "--to", "a1", "--file", "-", "t1"), "hand decision ask --to a1").out).fields["decision"]
	routed := host.post(t, fb.api("/decision/"+asked+"/answer"), `{"choice":"2. blue"}`, csrf)
	dataOf(t, routed, "the host answers a routed decision")
	receipt := asked + " answered · Hand sends it to a1"
	equal(t, str(at(parse(t, routed.body), "receipt")), receipt, "the receipt of a routed answer names the worker")
	header, badHeader := url.PathUnescape(routed.header.Get("X-Hand-Receipt"))
	check(t, badHeader == nil && header == receipt, "the receipt header says the same")
	ok(t, b.hand(t, "watch", "stop"), "hand watch stop with a routed answer")
	ok(t, b.hand(t, "attempt", "stop", "a1"), "attempt stop a1")
	ok(t, b.hand(t, "attempt", "clean", "a1"), "attempt clean a1")

	doctor := toon(b.hand(t, "doctor").out).tables["checks"]
	equal(t, checkRow(doctor, "board")["state"], "ok", "hand doctor: the board answers")
	matches(t, read(b.file("board.pid")), `(?m)^\d+ \S+ `+quote(filepath.Join(b.bin, "hand"+exe))+`\s*$`, "board.pid names the installed hand")
	equal(t, toon(ok(t, b.hand(t, "watch", "stop"), "hand watch stop").out).fields["watcher"], "not running", "no watcher runs without a supervisor")
	equal(t, toon(ok(t, b.hand(t, "board", "stop"), "hand board stop").out).fields["board"], "stopped", "hand board stop stops the board")
	check(t, !exists(b.file("board.pid")), "board.pid is gone")
	_, err := (&http.Client{Timeout: 3 * time.Second}).Get(fb.origin + "/api/v1/meta")
	check(t, err != nil, "the board no longer answers")
	equal(t, toon(ok(t, b.hand(t, "board", "stop"), "a second hand board stop").out).fields["board"], "not running", "a second stop says not running")
}

func secondFleet(t *testing.T, b *box, fb fleetBox) fleetBox {
	t.Helper()
	init := toon(ok(t, b.handWith(t, handOpts{cwd: b.second}, "init", "--name", "second"), "hand init makes a second local fleet").out).fields
	id := init["id"]
	check(t, id != "" && id != fb.id, "the second fleet has an identity of its own: "+id+" beside "+fb.id)
	equal(t, toon(ok(t, b.handWith(t, handOpts{cwd: b.second}, "board", "start"), "the running Board answers for the second fleet").out).fields["board"], "running", "the second fleet's hand board start finds the running Board")
	token := strings.TrimSpace(read(filepath.Join(b.second, "board.token")))
	check(t, token != "" && token != fb.token, "the second fleet has a token of its own, not the first fleet's")
	return fleetBox{origin: fb.origin, id: id, token: token}
}

func runnerChecks(t *testing.T, b *box, fb fleetBox, host, rn *client, csrf string) {
	machines := func() any {
		return at(dataOf(t, host.get(t, fb.api("/status")), "the host reads the status"), "machines")
	}
	check(t, machines() == nil, "the status lists no machines without a runner")
	link := dataOf(t, host.post(t, fb.api("/runners/link"), ``, csrf), "the host asks for a runner link")
	code := regexp.MustCompile(`[#&]c=([0-9A-Z]{10})&`).FindStringSubmatch(str(at(link, "link")))
	check(t, code != nil, "the runner link carries a pairing code")
	build := version + "+" + commit(t)
	body, _ := jsonString(obj{"code": code[1], "name": "laptop", "version": build})
	paired := dataOf(t, rn.post(t, fb.api("/runner/pair"), body, ""), "the runner pairs over the peer listener")
	rn.jar[str(at(paired, "cookie_name"))] = str(at(paired, "cookie_value"))
	row := func() map[string]string {
		return checkRow(toon(ok(t, b.hand(t, "doctor"), "hand doctor with a runner").out).tables["checks"], "runner laptop")
	}
	equal(t, row()["state"], "info", "hand doctor: a runner that never connected is info")
	batch := func() resp {
		return rn.do(t, http.MethodPost, fb.api("/runner/batch"), reqOpts{json: `{"items":[]}`, headers: map[string]string{"X-Hand-Version": build}})
	}
	equal(t, batch().status, 200, "the paired runner reports")
	equal(t, row()["state"], "ok", "hand doctor: a connected runner is ok")
	listed := machines()
	equal(t, []any{len(list(listed)), str(at(listed, "1.name")), str(at(listed, "1.state"))}, []any{2, "laptop", "connected"}, "the status lists the host and then the runner")
	equal(t, toon(ok(t, b.hand(t, "runner", "remove", "laptop"), "hand runner remove without --yes").out).fields["removed"], "no", "remove without --yes changes nothing")
	equal(t, batch().status, 200, "the runner stays paired")
	equal(t, toon(ok(t, b.hand(t, "runner", "remove", "laptop", "--yes"), "hand runner remove").out).fields["removed"], "yes", "the host removes the runner")
	gone := batch()
	refused(t, gone, 403, "revoked", "a removed runner is refused over the peer listener")
	check(t, gone.header.Get("X-Hand-Error") != "", "a removed runner is told why in X-Hand-Error")
	check(t, row() == nil, "hand doctor: the removed runner has no row")
	check(t, machines() == nil, "the status lists no machines once the runner is removed")
}

func companionChecks(t *testing.T, b *box, m made) {
	id := m.id
	endpoint := strings.Repeat("ab", 32)
	other := strings.Repeat("cd", 32)
	write(t, b.file("board.iroh"), "stopped\n")
	fb := startBoard(t, b)
	waitFor(t, "a Board restarted with the recorded setting starts the sidecar", func() bool {
		return regexp.MustCompile(`(?m)^ready [0-9a-f]{64} https://relay\.example\.test\./$`).MatchString(read(b.file("board.iroh")))
	})
	doctor := toon(ok(t, b.hand(t, "doctor"), "hand doctor with the sidecar running").out)
	equal(t, checkRow(doctor.tables["checks"], "iroh")["state"], "ok", "hand doctor: iroh is ok while the sidecar is ready")
	equal(t, doctor.fields["iroh_id"], endpoint, "hand doctor prints the endpoint ID")

	host := fb.host()
	csrf := str(at(dataOf(t, host.get(t, fb.api("/session")), "the host's session"), "csrf"))
	meta := dataOf(t, host.get(t, "/api/v1/meta"), "/api/v1/meta with the sidecar running")
	check(t, strings.Contains(host.get(t, "/api/v1/meta").body, endpoint) || at(meta, "iroh") != nil, "meta reports the sidecar")
	phone := dataOf(t, host.get(t, fb.api("/phone")), "the host reads the Companion state")
	equal(t, []any{str(at(phone, "iroh.state")), str(at(phone, "iroh.id"))}, []any{"ready", endpoint}, "the Companion state shows the sidecar ready, with its endpoint ID")
	app := dataOf(t, host.post(t, fb.api("/phone/app"), ``, csrf), "the host asks for a Hand app link")
	equal(t, len(list(at(app, "app.fleets"))), 1, "the app link answers the fleets it pairs: this fleet alone")
	refused(t, host.post(t, fb.api("/phone/code"), `{"base":"`+fb.origin+`"}`, csrf), 404, "not_found", "the pairing code route stays gone with the sidecar ready")
	matches(t, str(at(app, "app.link")), `^handboard://c#v=1&e=`+endpoint+`&f=`+id+`&c=[0-9A-Z]{10}&r=https%3A%2F%2Frelay\.example\.test\.%2F`, "the Hand app link is canonical, with this fleet and the relay")

	args := strings.Split(read(b.file("iroh", "stub.args")), "\n")
	flags := []string{}
	for i := 0; i < 6 && i < len(args); i += 2 {
		flags = append(flags, args[i])
	}
	equal(t, flags, []string{"--board", "--secret-file", "--key-dir"}, "the sidecar was started with the board address, the secret file and the key folder")
	equal(t, []any{filepath.Base(args[3]), filepath.Base(args[5]), filepath.Dir(args[3]) == filepath.Dir(args[5])}, []any{"board.peer", "iroh", true}, "the secret file and the key folder sit together in the Hand home")
	matches(t, args[1], `^127\.0\.0\.1:[0-9]+$`, "the sidecar is pointed at a loopback peer listener")
	secret := strings.TrimSpace(read(b.file("board.peer")))
	check(t, secret != "" && !strings.Contains(strings.Join(args, "\n"), secret), "the secret is in neither the sidecar arguments nor its environment")
	check(t, func() bool {
		for _, l := range args[6:] {
			if l != "" && !regexp.MustCompile(`(?i)^SystemRoot=`).MatchString(l) {
				return false
			}
		}
		return true
	}(), "the sidecar runs with an empty environment")

	peer := func(endpoint string) *client { return peerClient("http://"+args[1], args[1], endpoint, secret) }
	mint := func() string {
		d := dataOf(t, host.post(t, fb.api("/phone/app"), ``, csrf), "the host mints an app link")
		return regexp.MustCompile(`&c=([0-9A-Z]{10})&`).FindStringSubmatch(str(at(d, "app.link")))[1]
	}
	pair := func(c *client, code, name string) resp {
		body, _ := jsonString(obj{"code": code, "name": name})
		return c.post(t, fb.api("/pair"), body, "")
	}
	code := mint()
	refused(t, host.post(t, fb.api("/phone/app"), `{"base":"`+fb.origin+`"}`, csrf), 400, "bad_request", "an app link request with the old base key is refused")
	proxied := newClient(fb.origin, map[string]string{"X-Forwarded-For": "100.64.0.2", "X-Forwarded-Proto": "https"})
	refused(t, host.post(t, fb.api("/pair"), `{"code":"`+code+`","name":"loopback"}`, ""), 403, "forbidden", "a pairing request on the loopback listener is refused")
	refused(t, proxied.post(t, fb.api("/pair"), `{"code":"`+code+`","name":"proxied"}`, ""), 403, "forbidden", "a proxied pairing request is refused")
	equal(t, len(list(at(dataOf(t, host.get(t, fb.api("/phone")), "the host lists the Companions"), "devices"))), 0, "the refused pairings paired no Companion")
	phoneA := peer(endpoint)
	refused(t, pair(phoneA, "AAAAAAAAAA", "E2E phone"), 403, "wrong_code", "a wrong code is refused")
	refused(t, phoneA.post(t, fb.api("/pair"), `{"code":"`+code+`"}`, ""), 400, "bad_request", "a pairing body with no name is bad_request")
	refused(t, pair(phoneA, code, "bad\nname"), 400, "bad_name", "a name with a control character is refused before the code is spent")
	equal(t, phoneA.get(t, fb.api("/status")).status, 403, "an unpaired Companion is refused by the peer listener")
	paired := pair(phoneA, strings.ToLower(code), "E2E phone")
	pd := dataOf(t, paired, "the right code pairs the Companion")
	cookie := str(at(pd, "fleets.0.cookie_name"))
	value := str(at(pd, "fleets.0.cookie_value"))
	equal(t, cookie, "hand_phone_"+id, "the Companion gets the fleet's phone cookie name")
	check(t, len(value) > 20 && value != fb.token && !strings.Contains(paired.body, fb.token), "the Companion gets a device secret, never the fleet token")
	refused(t, pair(peer(other), code, "second phone"), 403, "code_used", "a code works once")
	phoneA.jar[cookie] = value

	psess := dataOf(t, phoneA.get(t, fb.api("/session")), "the paired Companion reads its session")
	pcsrf := str(at(psess, "csrf"))
	check(t, pcsrf != "" && pcsrf != fb.token, "the Companion's form token is its own")
	status := phoneA.get(t, fb.api("/status"))
	equal(t, status.status, 200, "the paired Companion reads the status")
	assertHeaders(t, status, "a Companion's status")
	alerts := dataOf(t, phoneA.get(t, fb.api("/alerts")), "the paired Companion reads the alerts")
	check(t, at(alerts, "stats.total") != nil, "the alerts answer carries its stats")
	equal(t, phoneA.get(t, fb.api("/tasks")).status, 200, "the paired Companion reads the tasks")
	feed := phoneA.get(t, "/"+id+"/alerts/feed?wait=0")
	equal(t, feed.status, 200, "the paired Companion reads the alert feed")
	matches(t, feed.header.Get("Content-Type"), `^application/json`, "the alert feed is JSON")
	equal(t, feed.header.Get("Content-Length"), strconv.Itoa(len(feed.body)), "the alert feed carries its Content-Length")
	feedBody := parse(t, feed.body)
	equal(t, []any{at(feedBody, "version"), at(feedBody, "fleet.id")}, []any{float64(1), id}, "the alert feed names its version and this fleet")
	check(t, at(feedBody, "alerts") != nil && at(feedBody, "cursor") != nil, "the alert feed carries its alerts and cursor")
	refused(t, phoneA.get(t, fb.api("/phone")), 403, "forbidden", "a paired Companion cannot read the Companion state")
	refused(t, phoneA.post(t, fb.api("/phone/app"), `{"fleets":["`+id+`"]}`, pcsrf), 403, "forbidden", "a paired Companion cannot mint an app link")
	refused(t, phoneA.post(t, fb.api("/session/revoke"), ``, ""), 403, "csrf_required", "signing out needs the Companion's form token")
	refused(t, host.post(t, fb.api("/session/revoke"), ``, csrf), 403, "forbidden", "the host session cannot sign itself out")
	onLoopback := newClient(fb.origin, nil)
	onLoopback.jar[cookie] = value
	check(t, onLoopback.get(t, fb.api("/status")).status != 200, "a Companion's cookie does not work on the loopback listener")
	check(t, peer(endpoint).get(t, fb.api("/status")).status != 200, "a Companion's cookie is not kept by the peer connection")
	wrongEndpoint := peer(other)
	wrongEndpoint.jar[cookie] = value
	check(t, wrongEndpoint.get(t, fb.api("/status")).status != 200, "a Companion's cookie does not work from another endpoint")

	listed := dataOf(t, host.get(t, fb.api("/phone")), "the host lists the paired Companion")
	devices := list(at(listed, "devices"))
	equal(t, len(devices), 1, "one Companion is paired")
	equal(t, []any{str(at(devices[0], "name")), str(at(devices[0], "login"))}, []any{"E2E phone", "iroh:" + endpoint}, "the host lists the Companion by name and its iroh login")
	label := str(at(devices[0], "phone"))
	matches(t, label, `^[0-9a-f]{16}$`, "the Companion has a label to revoke by")

	second := peer(other)
	secondPaired := dataOf(t, pair(second, mint(), "E2E tablet"), "a second Companion pairs with a second code")
	second.jar[cookie] = str(at(secondPaired, "fleets.0.cookie_value"))
	scsrf := str(at(dataOf(t, second.get(t, fb.api("/session")), "the second Companion reads its session"), "csrf"))
	equal(t, at(dataOf(t, second.post(t, fb.api("/session/revoke"), ``, scsrf), "the second Companion signs itself out"), "accepted"), true, "sign out answers accepted")
	gone := second.get(t, fb.api("/status"))
	check(t, gone.status == 403 && gone.header.Get("X-Hand-Error") != "", "a signed-out Companion is refused at once, with the reason in X-Hand-Error")
	equal(t, len(list(at(dataOf(t, host.get(t, fb.api("/phone")), "the host lists the Companions again"), "devices"))), 1, "the other Companion stays")
	equal(t, phoneA.get(t, fb.api("/status")).status, 200, "the other Companion still reads")

	refused(t, host.post(t, fb.api("/phone/revoke"), `{"phone":"`+label+`"}`, ""), 403, "csrf_required", "a revoke without the form token is refused")
	refused(t, host.post(t, fb.api("/phone/revoke"), `{}`, csrf), 400, "bad_request", "a revoke names a Companion")
	revoked := dataOf(t, host.post(t, fb.api("/phone/revoke"), `{"phone":"`+label+`"}`, csrf), "the host revokes the Companion")
	equal(t, len(list(at(revoked, "revoke.revoked"))), 1, "the revoke reached this fleet")
	away := phoneA.get(t, fb.api("/status"))
	check(t, away.status == 403 && away.header.Get("X-Hand-Error") != "", "the revoked Companion is refused at once, with the reason in X-Hand-Error")
	equal(t, phoneA.get(t, fb.api("/alerts")).status, 403, "the revoked Companion is refused the alerts")
	lostFeed := phoneA.get(t, "/"+id+"/alerts/feed?wait=0")
	check(t, lostFeed.status == 403 && lostFeed.header.Get("X-Hand-Error") != "", "the revoked Companion is refused the alert feed, with the reason in X-Hand-Error")
	equal(t, host.get(t, fb.api("/status")).status, 200, "the host stays signed in after the revoke")
	equal(t, len(list(at(dataOf(t, host.get(t, fb.api("/phone")), "the host lists no Companion"), "devices"))), 0, "no Companion is left")

	runnerChecks(t, b, fb, host, peer(strings.Repeat("ef", 32)), csrf)

	spare := secondFleet(t, b, fb)
	foreign := "f" + strings.Repeat("0", 12)
	both := newClient(fb.origin, nil)
	both.jar["hand_board_"+id] = fb.token
	both.jar["hand_board_"+spare.id] = spare.token
	both.jar["hand_board_"+foreign] = strings.Repeat("0", 48)
	fleetIDs := func(v any) []string {
		out := []string{}
		for _, f := range list(v) {
			out = append(out, str(at(f, "id")))
		}
		return out
	}
	state := dataOf(t, both.get(t, fb.api("/phone")), "the host reads the Companion state with both fleets' cookies")
	proven := fleetIDs(at(state, "fleets"))
	check(t, slices.Contains(proven, id), "the Companion state covers "+id+", the fleet its hand_board_"+id+" cookie proves")
	check(t, slices.Contains(proven, spare.id), "the Companion state covers "+spare.id+", the fleet its hand_board_"+spare.id+" cookie proves")
	equal(t, proven, []string{id, spare.id}, "the Companion state covers exactly the fleets the two cookies prove: "+id+" and "+spare.id)
	equal(t, []any{str(at(list(at(state, "fleets"))[0], "name")), str(at(list(at(state, "fleets"))[1], "name"))}, []any{"fleet", "second"}, "the Companion state names each fleet it covers")
	equal(t, []any{at(list(at(state, "fleets"))[0], "current"), at(list(at(state, "fleets"))[1], "current")}, []any{true, nil}, "the Companion state marks only the fleet the request is for as current")
	check(t, !slices.Contains(fleetIDs(at(state, "fleets")), foreign), "the Companion state does not address "+foreign+", a fleet the cookies do not prove")
	refused(t, host.post(t, fb.api("/phone/app"), `{"fleets":["`+spare.id+`"]}`, csrf), 403, "forbidden", "an app link for the second fleet is refused without its cookie: "+spare.id)
	minted := dataOf(t, both.post(t, fb.api("/phone/app"), `{"fleets":["`+spare.id+`"]}`, csrf), "the host mints an app link with both fleets' cookies")
	equal(t, fleetIDs(at(minted, "app.fleets")), []string{id, spare.id}, "the app link pairs the fleets the two cookies prove: "+id+" and "+spare.id)
	matches(t, str(at(minted, "app.link")), `^handboard://c#v=1&e=`+endpoint+`&f=`+id+`&c=[0-9A-Z]{10}&r=`, "the app link names this fleet as the host, with a code for both")
	refused(t, both.post(t, fb.api("/phone/app"), `{"fleets":["`+foreign+`"]}`, csrf), 403, "forbidden", "an app link naming "+foreign+" is refused: the cookies do not prove it")

	_ = os.Remove(b.file("iroh", "stub.stopped"))
	equal(t, toon(ok(t, b.hand(t, "board", "stop"), "hand board stop with the sidecar running").out).fields["board"], "stopped", "hand board stop stops the board")
	waitFor(t, "the sidecar exits when the Board is gone: its input closed", func() bool { return exists(b.file("iroh", "stub.stopped")) })
	_ = os.Remove(b.file("board.iroh"))
}

func updateChecks(t *testing.T, b *box, srv *server) {
	res := ok(t, b.handWith(t, handOpts{extra: map[string]string{"HAND_INSTALL_BASE": srv.base()}}, "update", "--check"), "hand update --check against the local release server")
	doc := toon(res.out)
	equal(t, doc.fields["status"], "up to date", "hand update --check says up to date")
	build := version + " stable " + commit(t)
	equal(t, doc.fields["from"], build, "the running build is the candidate")
	equal(t, doc.fields["to"], build, "the served build is the same commit")
	equal(t, doc.fields["luvus"], luvusTested+" kept", "the Luvus pin stays")
	check(t, srv.saw(func(r string) bool { return strings.HasPrefix(r, "/latest/download/") }), "hand update fetched from the stable channel")
}
