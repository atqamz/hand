package desktop

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func refsOnly(fleet, src string) string {
	md, _ := linkRefs(fleet, src, nil)
	return md
}

func ref(r string) string {
	return "[" + r + "](/f1/ref/" + r + ` "Open ` + r + `")`
}

var refCases = []struct {
	name, in string
	want     []string
}{
	{"four kinds", "t1 a2 d3 r4", []string{"t1", "a2", "d3", "r4"}},
	{"worker and issue stay plain", "w5 #6 owner/repo#7", nil},
	{"leading zero", "t01 t0 a007", nil},
	{"after word char", "at1 xt1 1t1 pt1", nil},
	{"after underscore", "x_t1 _t1", nil},
	{"after slash", "/t1 a/t1 foo/d1", nil},
	{"after backslash", `\t1`, nil},
	{"before word char", "t1x t1_ t12abc", nil},
	{"before dot word", "t1.go t1.x", nil},
	{"before dot space or end", "see t1. then t2.", []string{"t1", "t2"}},
	{"adjacent punctuation", "(t1), [a2]; \"d3\": r4!", []string{"t1", "a2", "d3", "r4"}},
	{"comma and dash", "t1,t2 a1-a2", []string{"t1", "t2", "a1", "a2"}},
	{"unicode before", "éa1 日t1", nil},
	{"unicode after", "a1é t1日", nil},
	{"unicode space", "x\u00a0t1", nil},
	{"long digit run", "t" + strings.Repeat("9", 400), []string{"t" + strings.Repeat("9", 400)}},
	{"no digits", "t a d r tdar", nil},
	{"code span", "run `t1` and ``a2 `x` ``", nil},
	{"code span then plain", "`t1` t2", []string{"t2"}},
	{"fence", "```\nt1\n```\n\nt2", []string{"t2"}},
	{"tilde fence", "~~~\nd1\n~~~\n\nd2", []string{"d2"}},
	{"indented code", "para\n\n    t1\n\nt2", []string{"t2"}},
	{"link text", "[t1](https://example.com/t1) t2", []string{"t2"}},
	{"link destination", "[x](/f1/ref/t1) and [y](https://example.com/a2)", nil},
	{"link to a bare name", "[y](t3)", nil},
	{"reference link", "[t1][x] and [x]\n\n[x]: https://example.com", nil},
	{"image alt", "![t1](https://example.com/a.png)", nil},
	{"autolink", "<https://example.com/t1> t2", []string{"t2"}},
	{"raw url", "https://example.com/a/t1 and https://example.com/?x=a2 t3", []string{"t3"}},
	{"www url", "www.example.com/t1 t2", []string{"t2"}},
	{"email", "me@t1.example t2", []string{"t2"}},
	{"inline html", "<span title=\"t1\">t2</span>", []string{"t2"}},
	{"html block", "<div>\nt1\n</div>\n\nt2", []string{"t2"}},
	{"heading", "# Plan for t1\n\n## a2", []string{"t1", "a2"}},
	{"list item", "- t1\n- a2\n  - d3\n1. r4", []string{"t1", "a2", "d3", "r4"}},
	{"table cell", "| ref | note |\n|---|---|\n| t1 | a2 |", []string{"t1", "a2"}},
	{"blockquote", "> see t1\n> and a2", []string{"t1", "a2"}},
	{"emphasis", "*t1* **a2** ~~d3~~ _r4_", []string{"t1", "a2", "d3", "r4"}},
	{"emphasis edge", "_see t1_ **d3.**", []string{"t1", "d3"}},
	{"double underscore", "__a2__", []string{"a2"}},
	{"underscore inside word", "snake_t1_case", nil},
	{"escaped", `\*t1\*`, []string{"t1"}},
	{"entity", "a &amp; t1", []string{"t1"}},
	{"line start and end", "t1\na2\n\nd3\n", []string{"t1", "a2", "d3"}},
	{"crlf", "t1\r\na2\r\n", []string{"t1", "a2"}},
	{"already linked", "[t1](/f1/ref/t1) t2", []string{"t2"}},
	{"footnote", "x[^1]\n\n[^1]: see t1", []string{"t1"}},
	{"empty", "", nil},
}

func TestLinkRefsGrammar(t *testing.T) {
	for _, tc := range refCases {
		t.Run(tc.name, func(t *testing.T) {
			got := refsOnly("f1", tc.in)
			var found []string
			for _, m := range regexp.MustCompile(`\[([tdar][0-9]+)\]\(/f1/ref/([tdar][0-9]+) "Open ([tdar][0-9]+)"\)`).FindAllStringSubmatch(got, -1) {
				if m[1] != m[2] || m[2] != m[3] {
					t.Fatalf("link %q is not for one ref", m[0])
				}
				found = append(found, m[1])
			}
			if strings.Join(found, " ") != strings.Join(tc.want, " ") {
				t.Fatalf("refsOnly(%q)\n got %q\nwant refs %q", tc.in, got, tc.want)
			}
			if len(tc.want) == 0 && got != tc.in {
				t.Fatalf("refsOnly(%q) changed the text: %q", tc.in, got)
			}
		})
	}
}

func TestLinkRefsOtherFleetIDs(t *testing.T) {
	for _, id := range []string{"", "a b", "a)b", "a/b", "é", "a\"b", "a\nb"} {
		if got := refsOnly(id, "t1"); got != "t1" {
			t.Errorf("fleet %q: %q", id, got)
		}
	}
	if got := refsOnly("fab28ae721878", "t1"); got != "[t1](/fab28ae721878/ref/t1 \"Open t1\")" {
		t.Errorf("got %q", got)
	}
}

func TestLinkRefsIsIdempotentOnItsOutput(t *testing.T) {
	once := refsOnly("f1", "t1 and `a2` and [d3](x) r4")
	if twice := refsOnly("f1", once); twice != once {
		t.Fatalf("second pass changed %q to %q", once, twice)
	}
}

func TestLinkRefsStaysLinearInTheInlinesOfOneParagraph(t *testing.T) {
	src := strings.Repeat("*a* t1 ", 20000)
	start := time.Now()
	got := refsOnly("f1", src)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("linkRefs took %v", d)
	}
	if n := strings.Count(got, "/f1/ref/t1"); n != 20000 {
		t.Fatalf("linked %d refs, want 20000", n)
	}
}

func TestTheRefMemoKeepsWhatItLinkedAndStaysBounded(t *testing.T) {
	a := &App{Fleet: Fleet{ID: "f1"}}
	if got := a.linked("see t1"); got != "see "+ref("t1") {
		t.Fatalf("got %q", got)
	}
	k := refKey{fleet: "f1", src: "see t1", paths: true}
	a.refMemo[k] = refVal{md: "kept"}
	if got := a.linked("see t1"); got != "kept" {
		t.Fatalf("the memo was not read: %q", got)
	}
	for i := 0; i < 3*refMemoMax; i++ {
		a.linked("t" + strconv.Itoa(i+1))
		if len(a.refMemo) > refMemoMax {
			t.Fatalf("memo holds %d entries after %d", len(a.refMemo), i+1)
		}
	}
	big := strings.Repeat("x ", refMemoSrcMax) + "t1"
	a.linked(big)
	if _, ok := a.refMemo[refKey{fleet: "f1", src: big, paths: true}]; ok {
		t.Fatal("a source over the cap was kept")
	}
	mid := strings.Repeat("x ", refMemoSrcMax/4)
	for i := 0; i < 200; i++ {
		a.linked(mid + strconv.Itoa(i) + " t1")
		if a.refMemoBytes > refMemoBytesMax {
			t.Fatalf("memo holds %d bytes", a.refMemoBytes)
		}
	}
}

var literalCases = []struct{ name, in, want string }{
	{"no ref", "run the tests", ""},
	{"plain kinds", "w5 #6 owner/repo#7 xt1 t01", ""},
	{"code span", "`t1` and `` a2 ``", ""},
	{"existing link", "[t1](https://example.com/a2) [x](t3)", ""},
	{"four kinds", "t1 a2 d3 r4", "{t1} {a2} {d3} {r4}"},
	{"punctuation is literal", "(t1)*_#-[x]<b>&amp;$\\", "({t1})*_#-[x]<b>&amp;$\\"},
	{"lines", "t1\r\n\n  a2\n    d3\n\tr4 t5", "{t1}\r\n\n  {a2}\n    {d3}\n\t{r4} {t5}"},
	{"inside a list and a quote", "- t1\n> a2", "- {t1}\n> {a2}"},
	{"fence", "```\nt1\n```\nt2", "```\nt1\n```\n{t2}"},
	{"unicode", "日 t1 é", "日 {t1} é"},
	{"unicode neighbours", "日t1 éa2 t3日", ""},
	{"web addresses", "at https://example.com/a2?x=t3, <http://example.com/d1> or www.example.com.", "at {https://example.com/a2?x=t3}, {<http://example.com/d1>} or {www.example.com}."},
	{"no web address", "mailto:me@example.com ftp://example.com/x", ""},
	{"www address alone", "see www.google.com.", "see {www.google.com}."},
	{"paths", "see /srv/a.md and `reports/b.md`, not `reports/c.md`", "see {/srv/a.md} and {`reports/b.md`}, not `reports/c.md`"},
}

func marked(fleet, src string) string {
	rel := func(p string) string {
		if p == "/srv/a.md" || p == "reports/b.md" {
			return p
		}
		return ""
	}
	links, _ := literalLinks(fleet, src, rel)
	if len(links) == 0 {
		return ""
	}
	var b strings.Builder
	at := 0
	for _, l := range links {
		b.WriteString(src[at:l.From] + "{" + src[l.From:l.To] + "}")
		at = l.To
	}
	return b.String() + src[at:]
}

func TestLiteralLinksKeepTypedTextAndFindWhatToOpen(t *testing.T) {
	for _, tc := range literalCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := marked("f1", tc.in); got != tc.want {
				t.Fatalf("marked(%q)\n got %q\nwant %q", tc.in, got, tc.want)
			}
		})
	}
	if got := marked("", "t1"); got != "" {
		t.Fatalf("no fleet: %q", got)
	}
	if got := marked("f 1", "t1"); got != "" {
		t.Fatalf("a fleet id that is not one: %q", got)
	}
}

func TestLiteralLinksStayFastOnALongLine(t *testing.T) {
	src := "t1 " + strings.Repeat("a*b_c <d> t2 ", 100000)
	start := time.Now()
	if got, _ := literalLinks("f1", src, nil); len(got) == 0 || got[0].Dest != "/f1/ref/t1" {
		t.Fatalf("got %d links", len(got))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestTheRefMemoIsPerFleetAndPerKind(t *testing.T) {
	a := &App{Fleet: Fleet{ID: "f1"}}
	const src = "see t1!"
	first, firstLit := a.linked(src), a.literal(src)
	if first != "see "+ref("t1")+"!" || len(firstLit) != 1 || firstLit[0].Dest != "/f1/ref/t1" {
		t.Fatalf("got %q, %v", first, firstLit)
	}
	a.Fleet.ID = "f2"
	second, secondLit := a.linked(src), a.literal(src)
	if second != strings.ReplaceAll(first, "/f1/", "/f2/") || len(secondLit) != 1 || secondLit[0].Dest != "/f2/ref/t1" {
		t.Fatalf("a stale entry of the other fleet: %q, %v", second, secondLit)
	}
	a.Fleet.ID = "f1"
	if a.linked(src) != first || !slices.Equal(a.literal(src), firstLit) {
		t.Fatal("switching back lost the first fleet's entries")
	}
}
