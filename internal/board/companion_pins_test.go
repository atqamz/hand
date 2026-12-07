package board_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestThePairPageStylesEveryPartItUses(t *testing.T) {
	css := asset(t, "board.css")
	for _, rule := range []string{
		".part-body{display:grid;gap:var(--space-10);padding:var(--space-12)}",
		".part-body>p{margin:0}",
		".pair-form{display:grid;gap:var(--space-8);max-width:440px}",
		".pair-form input{width:100%}",
		".pair-form button{justify-self:start}",
		".field-error{margin:0;color:var(--fail);font-size:14px}",
		".devices{margin:0;padding:0;list-style:none}",
		".device{display:flex;align-items:center;gap:var(--space-12);padding:var(--space-8) 0;border-bottom:1px solid var(--line)}",
		".dev-text{display:grid;flex:1;gap:var(--space-2);min-width:0;overflow-wrap:anywhere}",
	} {
		contains(t, "board.css", css, "\n"+rule+"\n")
	}
}

func TestThePhoneScriptPinsItsFlow(t *testing.T) {
	js := asset(t, "app.js")
	contains(t, "app.js", js,
		`const pairForm = document.querySelector("form[data-pair]");`,
		`code.value = decodeURIComponent(location.hash.slice(1));`,
		`history.replaceState(null, "", location.pathname);`,
		`(code.value ? pairForm.querySelector("#name") : code).focus();`,
		`body.dataset.session === "phone" ? "Signed out: pair again from the Hand window on the host" : "Signed out: use the Hand window, or pair a Companion"`,
		`{ path: "Path", link: "Link" }[b.dataset.copy]`)
	lacks(t, "app.js", js, `location.hash = `, `location.search`, `eval(`, "document.write", "addressKey", "form[data-address]")
	if n := strings.Count(js, "const pairForm ="); n != 1 {
		t.Fatalf("%d declarations of pairForm", n)
	}
}

func TestThePairPageIsStaticMarkupWithNoInlineCode(t *testing.T) {
	p := newCompanionRig(t)
	companion := p.pair()
	pages := map[string]string{
		"pair":     p.do("GET", "/pair", nil, nil, viaServe).Body.String(),
		"pair bad": p.tryPair("AAAAA-AAAAA", "100.64.0.7").Body.String(),
		"revoked":  p.do("GET", "/", nil, &http.Cookie{Name: companion.Name, Value: "1." + strings.Repeat("0", 64)}, viaServe).Body.String(),
		"funnel":   p.do("GET", "/", nil, host, map[string]string{"Tailscale-Funnel-Request": "?1"}).Body.String(),
	}
	inline := regexp.MustCompile(`(?i)\sstyle=|<style|<script[^>]*>[^<]|\son[a-z]+=|javascript:`)
	for name, body := range pages {
		if m := inline.FindString(body); m != "" {
			t.Errorf("%s page holds inline code %q", name, m)
		}
		lacks(t, name+" page", body, "Desk", "<img ", `<svg class="qr"`)
		if n := strings.Count(body, "<script"); n != 1 {
			t.Errorf("%s page has %d script tags, want the one app.js", name, n)
		}
	}
	contains(t, "pair", pages["pair"], `<input id="code" name="code" required autocomplete="one-time-code" autocapitalize="characters"`, `<input id="name" name="name" maxlength="40" autocomplete="off" value="Companion">`, `<button class="primary">Pair</button>`)
	lacks(t, "pair", pages["pair"], `<input type="hidden"`, `name="csrf"`, `name="base"`)
	for _, name := range []string{"pair", "pair bad", "revoked", "funnel"} {
		lacks(t, name+" page", pages[name], token, companion.Value, strings.SplitN(companion.Value, ".", 2)[1])
	}
}
