package board_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestTheFleetListIsQuiet(t *testing.T) {
	links := []board.FleetLink{{ID: "f6b63e98d4af2", Name: "hand"}, {ID: "fda07bc0c8b0f", Name: "work"}}
	host := func(loopback bool, fleets []board.FleetLink) string {
		h := board.NewHost(board.HostOptions{Loopback: loopback, Resolve: func(string) (string, error) { return "", state.ErrNotFound }, List: func() ([]board.FleetLink, error) { return fleets, nil }})
		return fetch(h, "/").Body.String()
	}
	loop := host(true, links)
	for _, l := range links {
		row := regexp.MustCompile(`<li class="row fleet tint-[0-9]+">[\s\S]*?</li>`).FindAllString(loop, -1)
		found := false
		for _, r := range row {
			if strings.Contains(r, `href="/`+l.ID+`/"`) {
				found = true
				contains(t, "fleet row", r, l.Name, `title="`+l.Name+`"`, `<span class="ref">`+l.ID+`</span>`, `class="fleet-name"`)
			}
		}
		if !found {
			t.Fatalf("no row for %s:\n%s", l.ID, loop)
		}
	}
	network := host(false, links)
	contains(t, "network list", network, "fleet's link")
	lacks(t, "network list", network, "f6b63e98d4af2", "work", `class="row fleet`)
	contains(t, "empty list", host(true, nil), "Run <code>hand init</code> in a folder")
}

func TestTheFirstRunState(t *testing.T) {
	body := get(t, board.New(open(t), token, board.Options{Controls: true, Control: func(context.Context, ...string) (string, error) { return "", nil }}), "/")
	contains(t, "first run", body, "All clear", `action="/supervisor/start"`, `name="harness"`, `<p class="quiet">No tasks yet.</p>`, `<span class="word">no supervisor</span>`)
	lacks(t, "first run", body, "hand task add", "They appear here")
}

func TestTheReadOnlyBoard(t *testing.T) {
	fx := newFixture(t)
	fx.options.Controls = false
	fx.status = "blocked"
	fx.supervisor(t, state.AttemptRunning, "gen-1")
	seed(t, fx.st)
	body := get(t, fx.handler(), "/")
	lacks(t, "read-only board", body, `id="composer"`, `action="/supervisor/keys"`, `action="/supervisor/resume"`, `action="/supervisor/stop"`, `action="/supervisor/interrupt"`, `action="/supervisor/start"`, `class="skip"`, `#composer-text`)
	contains(t, "read-only board", body, "Read-only: this board listens on a network address. Message the supervisor from a board on loopback.")
}

func TestTheReadOnlyBoardSaysWhyWithoutASupervisor(t *testing.T) {
	fx := newFixture(t)
	fx.options.Controls = false
	workerAttempt(t, fx.st, active(t, fx.st, "Fix login").ID)
	body := get(t, fx.handler(), "/")
	contains(t, "network board", region(body, "queue"), `data-kind="nosup"`, "Start it from a board on loopback.")
	contains(t, "network board", body, "Read-only: this board listens on a network address.")
	lacks(t, "network board", body, "Start one in Chat", `class="skip"`, `id="composer-text"`)
}

func TestErrorPagesKeepNoPaths(t *testing.T) {
	fx := newFixture(t)
	fx.supervisor(t, state.AttemptRunning, "gen-1")
	fx.fail = errors.New("stop failed at /home/me/.secret/fleet/hand.db")
	rec := request(fx.handler(), "POST", "/supervisor/stop", url.Values{"csrf": {token}}, true)
	body := rec.Body.String()
	if rec.Code != http.StatusInternalServerError || strings.Contains(body, "/home/me") || !strings.Contains(body, "hand.db") {
		t.Fatalf("error page = %d:\n%s", rec.Code, body)
	}
	contains(t, "error page", body, `<article class="card error">`, `href="/"`)
	contains(t, "css", asset(t, "board.css"), `.card.error .back{margin:0;padding:0 var(--space-12) var(--space-12)}`)
}

func TestDecisionShowsItsHeadlineAndMarkdownBody(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	task := active(t, fx.st, "Fix login")
	if _, err := fx.st.Ask(ctx, task.ID, "Pick how to publish the docs\n\nSee t1, then **pick**:\n\n1. From CI\n2. From a wiki"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Ask(ctx, task.ID, "Ship it?"); err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	q := region(get(t, h, "/"), "queue")
	contains(t, "needs", q, `<span class="wait-title" title="Pick how to publish the docs">Pick how to publish the docs</span>`, "<strong>pick</strong>", "<li>From CI</li>", "<code>hand decision answer d1 \"your answer\"</code>")
	lacks(t, "needs", q, "<li>1.", `href="/ref/t1"`, `type="radio"`)
}

func TestUnknownPathsUseTheErrorPage(t *testing.T) {
	rec := request(board.New(open(t), token, board.Options{}), "GET", "/nope", nil, true)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `<header class="masthead">`) || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("unknown path = %d %q:\n%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestWrongMethodUsesTheErrorPage(t *testing.T) {
	rec := request(board.New(open(t), token, board.Options{}), "GET", "/supervisor/stop", nil, true)
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Body.String(), `<header class="masthead">`) {
		t.Fatalf("wrong method = %d:\n%s", rec.Code, rec.Body.String())
	}
}

func TestThe403PageNamesTheHandWindow(t *testing.T) {
	rec := request(board.New(open(t), token, board.Options{}), "GET", "/", nil, false)
	body := rec.Body.String()
	if rec.Code != http.StatusForbidden || !strings.Contains(body, "no command signs one in. Use the Hand window") || strings.Contains(body, "`") {
		t.Fatalf("403 = %d:\n%s", rec.Code, body)
	}
}

func TestTheFleetPageHasASkipLinkAndALinkState(t *testing.T) {
	fx := newFixture(t)
	page := get(t, fx.handler(), "/")
	contains(t, "fleet page", page, `<a class="skip" href="#composer-text">Skip to the message box</a>`, `id="composer-text"`, `<p id="link" class="link-state" role="status" hidden></p>`)
	fx.options.Controls = false
	lacks(t, "network page", get(t, fx.handler(), "/"), `class="skip"`)
	if n := strings.Index(page, `class="skip"`); n < 0 || n > strings.Index(page, `<header class="masthead">`) {
		t.Fatal("the skip link must come before the masthead")
	}
}

func TestALostLinkDimsTheStatusAndQuietsTheIcon(t *testing.T) {
	js, css := asset(t, "app.js"), asset(t, "board.css")
	if !strings.Contains(js, `document.body.dataset.link = "lost";`) || !strings.Contains(js, "delete document.body.dataset.link;") || !strings.Contains(js, `document.body.dataset.link === "lost" ? plain`) {
		t.Fatal("app.js does not mark a lost link on the body, clear it, and quiet the icon")
	}
	contains(t, "css", css, "body[data-link=lost] .strip .status-line{opacity:.45}")
	contains(t, "app.js", js, `.querySelector(".pill .word")`, `now.dataset.was = now.textContent;`, `now.textContent = "unknown";`, `back.textContent = back.dataset.was;`)
}

func TestALostLinkOffersAReload(t *testing.T) {
	js := asset(t, "app.js")
	contains(t, "app.js", js,
		`reload.textContent = "Reload";`,
		`location.reload();`,
		`link.replaceChildren(document.createTextNode(message + " "), reload);`)
}

func TestTheLostLinkIsABandUnderTheMasthead(t *testing.T) {
	fx := newFixture(t)
	page := get(t, fx.handler(), "/")
	band, header := strings.Index(page, `<p id="link"`), strings.Index(page, `<header class="masthead">`)
	if band < header || band > strings.Index(page, `</header>`) || band < strings.Index(page, `<nav class="tabs"`) || band > strings.Index(page, `id="composer"`) {
		t.Fatal("the link band must close the masthead, after the tabs and before the composer")
	}
	css := asset(t, "board.css")
	contains(t, "css", css,
		".link-state{margin:0;padding:var(--space-6) var(--space-16);border-top:1px solid var(--line);background:var(--wait-bg);color:var(--fg);font-size:14px;line-height:20px}",
		".masthead:has(>.link-state:not([hidden])){flex-wrap:wrap}",
		".masthead>.link-state{flex:1 0 100%}",
		"body[data-page=fleet] .link-state{padding-inline:var(--space-24)}")
}

func TestASilentStreamIsWatchedAndAnswered(t *testing.T) {
	js := asset(t, "app.js")
	contains(t, "app.js", js,
		`source.addEventListener("beat", () => {`,
		"heard = Date.now();",
		"Date.now() - heard < 35000",
		"lost ||= heard;",
		"}, 5000);",
		"`Connection lost since ${at}`")
	if strings.Count(js, "heard = Date.now();") != 5 {
		t.Fatal("app.js must declare the heard time and set it at the stream start, open, beat and each region event")
	}
	lacks(t, "app.js", js, "Board offline since")
}

func TestAPollThatWorksReopensTheStream(t *testing.T) {
	js := asset(t, "app.js")
	_, rest, _ := strings.Cut(js, "const refresh = async () => {")
	body, _, _ := strings.Cut(rest, "const follow = () => {")
	if !strings.Contains(body, "follow();") {
		t.Fatal("a successful refresh does not reopen the event stream")
	}
}

func TestTheTaskPageStylesItsColumnsAndPhoneOrder(t *testing.T) {
	css := asset(t, "board.css")
	contains(t, "columns", css,
		".thread:has(.task-grid){max-width:1120px}",
		".task-grid{display:grid;grid-template-columns:minmax(0,1fr) 300px;gap:var(--space-24) 40px;align-items:start}",
		".task-side{position:sticky;top:calc(var(--mast) + 16px);max-height:calc(100dvh - var(--mast) - 32px);",
		".delivered .url{max-width:100%;",
		"overflow-wrap:anywhere}")
	contains(t, "phone order", css, "@media (max-width:999px){.task-grid{grid-template-columns:minmax(0,1fr)}.task-side{order:-1;position:static;max-height:none;overflow:visible}}")
	contains(t, "masthead", css, "body:not([data-page=fleet]):has(main>.task-grid) .masthead-inner{padding-inline:max(var(--space-16),calc((100% - 1088px)/2))}")
	contains(t, "report head", css, `.card.report>header.slug{display:grid;grid-template-columns:auto minmax(0,1fr) auto;grid-template-areas:"who title act" ". meta act";`)
	if flex, grid := strings.Index(css, ":is(.thread,.task-main)>.card>header.slug{display:flex"), strings.Index(css, ".card.report>header.slug{display:grid"); flex < 0 || grid < flex {
		t.Fatal("the report header grid must come after the card header flex rule it ties with in specificity")
	}
	contains(t, "phone report head", block(t, css, "@media (max-width:599px){"), `.task-main>.card.report>header.slug{grid-template-columns:auto minmax(0,1fr);grid-template-areas:"who title" "meta meta" "act act"}`)
}
