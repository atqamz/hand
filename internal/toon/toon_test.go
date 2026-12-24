package toon

import "testing"

func TestRenderFieldsRowsListsAndHelp(t *testing.T) {
	var d Doc
	d.Field("home", "/tmp/h")
	d.Field("count", "2")
	d.Rows("tasks", []string{"id", "title"}, [][]string{{"t1", "fix, now"}, {"t2", ""}})
	d.List("memory", []string{"line one", "line\ntwo"})
	d.Help("run `hand orient`")
	want := "home: /tmp/h\n" +
		"count: 2\n" +
		"tasks[2]{id,title}:\n" +
		"  t1,\"fix, now\"\n" +
		"  t2,\"\"\n" +
		"memory[2]:\n" +
		"  - line one\n" +
		"  - line two\n" +
		"help[1]:\n" +
		"  - run `hand orient`\n"
	if got := d.String(); got != want {
		t.Fatalf("render =\n%q\nwant\n%q", got, want)
	}
}

func TestTextRendersAnIndentedBlock(t *testing.T) {
	var d Doc
	d.Text("screen", "one, \"two\"\n\n  three\n\n")
	d.Text("crlf", "a\r\nb\rc\r\n")
	d.Text("none", "\n")
	want := "screen: |\n  one, \"two\"\n\n    three\ncrlf: |\n  a\n  b\n  c\nnone: \"\"\n"
	if got := d.String(); got != want {
		t.Fatalf("render = %q, want %q", got, want)
	}
}

func TestTextDropsEscapeSequencesAndControlBytes(t *testing.T) {
	var d Doc
	d.Text("screen", "\x1b]0;owned\x07\x1b[2J\x1b[1;31mred\x1b[0m\x1b[H ok\x00\x07\x7f\u009b\x1b]8;;http://x\x1b\\link\tend\nnext")
	want := "screen: |\n  red ok" + "link\tend\n  next\n"
	if got := d.String(); got != want {
		t.Fatalf("render = %q, want %q", got, want)
	}
}

func TestTextDropsEveryStringControl(t *testing.T) {
	for _, intro := range []string{"P", "]", "X", "^", "_"} {
		var d Doc
		d.Text("screen", "a\x1b"+intro+"payload;1\x1b\\b\x1b"+intro+"more\x07c")
		if got, want := d.String(), "screen: |\n  abc\n"; got != want {
			t.Fatalf("ESC %s: render = %q, want %q", intro, got, want)
		}
	}
}

func TestEmptyRowsStillRenderHeader(t *testing.T) {
	var d Doc
	d.Rows("active", []string{"id"}, nil)
	if got, want := d.String(), "active[0]{id}:\n"; got != want {
		t.Fatalf("render = %q, want %q", got, want)
	}
}

func TestReplaceHintsTouchesOnlyHelpAndMoreLines(t *testing.T) {
	var d Doc
	d.Field("title", "`hand x` stays")
	d.Field("inbox_more", "10 of 12 shown; run `hand task list`")
	d.Field("offers", "2 open; run `hand task list`")
	d.Help("Run `hand orient`", "then `hand wait`")
	d.ReplaceHints("`hand ", "`hand-next ")
	want := "title: `hand x` stays\ninbox_more: 10 of 12 shown; run `hand-next task list`\noffers: 2 open; run `hand-next task list`\nhelp[2]:\n  - Run `hand-next orient`\n  - then `hand-next wait`\n"
	if got := d.String(); got != want {
		t.Fatalf("doc = %q, want %q", got, want)
	}
}

func TestShellWordNamesAFolderLiterallyInPowerShell(t *testing.T) {
	for in, want := range map[string]string{
		`C:\fleets\plain`:           `"C:\fleets\plain"`,
		`C:\Users\O'Brien\my fleet`: `"C:\Users\O'Brien\my fleet"`,
		`C:\fleets\$draft`:          `'C:\fleets\$draft'`,
		"C:\\fleets\\a`b":           "'C:\\fleets\\a`b'",
		`C:\fleets\O'Brien $x`:      `'C:\fleets\O''Brien $x'`,
		"C:\\fleets\\\u201cq\u201d": "'C:\\fleets\\\u201cq\u201d'",
		"C:\\fleets\\q\u201e":       "'C:\\fleets\\q\u201e'",
		"C:\\fleets\\$\u2019":       "'C:\\fleets\\$\u2019\u2019'",
	} {
		if got := shellWord("windows", in); got != want {
			t.Errorf("windows %q = %s, want %s", in, got, want)
		}
	}
	if got := shellWord("linux", `/srv/$draft`); got != `'/srv/$draft'` {
		t.Errorf("linux = %s", got)
	}
}
