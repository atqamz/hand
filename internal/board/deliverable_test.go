package board_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestDeliverables(t *testing.T) {
	d := func(ref, kind string) board.Deliverable { return board.Deliverable{Ref: ref, Kind: kind} }
	for _, c := range []struct {
		name string
		body string
		want []board.Deliverable
	}{
		{"explicit url", "Done.\nDelivered: https://docs.example.com/notes/q3-review", []board.Deliverable{d("https://docs.example.com/notes/q3-review", "link")}},
		{"explicit posix path", "Delivered: /home/me/work/notes/2026-10-03-findings.md", []board.Deliverable{d("/home/me/work/notes/2026-10-03-findings.md", "file")}},
		{"explicit windows drive path", `Delivered: C:\Users\me\out\report.docx`, []board.Deliverable{d(`C:\Users\me\out\report.docx`, "file")}},
		{"explicit windows forward slashes", "Delivered: C:/Users/me/out", []board.Deliverable{d("C:/Users/me/out", "file")}},
		{"explicit unc path", `Delivered: \\server\share\out\report.docx`, []board.Deliverable{d(`\\server\share\out\report.docx`, "file")}},
		{"path with spaces", "Delivered: /home/me/My Notes/a b.md", []board.Deliverable{d("/home/me/My Notes/a b.md", "file")}},
		{"explicit change request keeps its kind", "Delivered: https://github.com/atqamz/hand/pull/800", []board.Deliverable{d("https://github.com/atqamz/hand/pull/800", "PR")}},
		{"explicit merge request", "Delivered: https://gitlab.com/g/sub/proj/-/merge_requests/5", []board.Deliverable{d("https://gitlab.com/g/sub/proj/-/merge_requests/5", "MR")}},
		{"backticks, bullet and CRLF", "- Delivered: `https://example.com/a`\r\nDelivered: /tmp/x\r\n", []board.Deliverable{d("https://example.com/a", "link"), d("/tmp/x", "file")}},
		{"file scheme ignored", "Delivered: file:///home/me/a.md", nil},
		{"other scheme ignored", "Delivered: ftp://example.com/a\nDelivered: javascript:alert(1)\nDelivered: mailto:a@b.c", nil},
		{"forward-slash unc ignored", "Delivered: //host/share/a.md", nil},
		{"relative path ignored", "Delivered: notes/a.md\nDelivered: ./a.md\nDelivered: ~/a.md", nil},
		{"prose ignored", "Delivered: the report\nDelivered:\nDelivered: https://", nil},
		{"url with a space ignored", "Delivered: https://example.com/a b", nil},
		{"not at the line start", "I Delivered: /tmp/x", nil},
		{"fallback github", "PR: https://github.com/atqamz/hand/pull/42 opened", []board.Deliverable{d("https://github.com/atqamz/hand/pull/42", "PR")}},
		{"fallback gitea and forgejo", "https://codeberg.org/o/r/pulls/7", []board.Deliverable{d("https://codeberg.org/o/r/pulls/7", "PR")}},
		{"fallback gitlab with subgroups", "see (https://gitlab.com/g/sub/deeper/proj/-/merge_requests/12).", []board.Deliverable{d("https://gitlab.com/g/sub/deeper/proj/-/merge_requests/12", "MR")}},
		{"fallback bitbucket", "https://bitbucket.org/w/r/pull-requests/3", []board.Deliverable{d("https://bitbucket.org/w/r/pull-requests/3", "PR")}},
		{"fallback stops at the number", "https://github.com/a/b/pull/9/files#diff", []board.Deliverable{d("https://github.com/a/b/pull/9", "PR")}},
		{"github issue is not a deliverable", "Fixes https://github.com/atqamz/hand/issues/796 and https://example.com/docs", nil},
		{"explicit wins over fallback", "https://github.com/a/b/pull/1\nDelivered: /tmp/out.md\nhttps://github.com/a/b/pull/2", []board.Deliverable{d("/tmp/out.md", "file")}},
		{"an invalid explicit line still blocks the fallback", "Delivered: pending\nhttps://github.com/a/b/pull/2", nil},
		{"duplicates removed", "https://github.com/a/b/pull/1 https://github.com/a/b/pull/2 https://github.com/a/b/pull/1", []board.Deliverable{d("https://github.com/a/b/pull/1", "PR"), d("https://github.com/a/b/pull/2", "PR")}},
		{"explicit duplicates removed", "Delivered: /tmp/a\nDelivered: /tmp/b\nDelivered: /tmp/a", []board.Deliverable{d("/tmp/a", "file"), d("/tmp/b", "file")}},
	} {
		if got := board.Deliverables(c.body); !slices.Equal(got, c.want) {
			t.Errorf("%s: Deliverables = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestQueueRowShowsTheNewestDeliverableOnly(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	task := active(t, st, "Two deliverables")
	a := attempt(t, st, task.ID, state.AttemptRunning, "")
	for _, body := range []string{"https://github.com/atqamz/hand/pull/7", "Delivered: https://docs.example.com/a\nDelivered: https://docs.example.com/b"} {
		if _, err := st.AddReport(ctx, a.ID, state.ReportProgress, body); err != nil {
			t.Fatal(err)
		}
	}
	row := checks(get(t, board.New(st, token, board.Options{}), "/"))["t1"]
	if n := strings.Count(row, `data-tone="link"`); n != 1 || !strings.Contains(row, `href="https://docs.example.com/b" target="_blank" rel="noopener noreferrer">link</a>`) {
		t.Fatalf("row = %s", row)
	}
}

func TestLongPathChipStaysOnTheMetaLine(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	task := active(t, st, "Long path")
	a := attempt(t, st, task.ID, state.AttemptRunning, "")
	name := strings.Repeat("n", 190) + ".md"
	if _, err := st.AddReport(ctx, a.ID, state.ReportProgress, "Delivered: /"+strings.Repeat("d/", 3)+name); err != nil {
		t.Fatal(err)
	}
	row := checks(get(t, board.New(st, token, board.Options{}), "/"))["t1"]
	chip := `<span class="file" title="/d/d/d/` + name + `">file: ` + name + `</span>`
	if body := strings.Index(row, `<span class="check-body">`); body < 0 || !strings.Contains(row[body:], chip+`</span></span>`) {
		t.Fatalf("chip is outside .check-body: %s", row)
	}
}

func TestFileChipIsCappedTextAndALinkInsideTheFleet(t *testing.T) {
	css := asset(t, "board.css")
	contains(t, "board.css", css, ".file{display:inline-block;max-width:32ch;overflow:hidden;color:var(--muted);font-family:var(--mono);font-size:12px;line-height:18px;text-overflow:ellipsis;white-space:nowrap;vertical-align:bottom}", "a.file,.delivered a.url{color:var(--accent)}")
	lacks(t, "board.css", css, "min(100%,32ch)", ".archive .task-row{")
}

func TestNewestMergesReportsAndSupervisorEventsByTime(t *testing.T) {
	d := func(ref, kind string) board.Deliverable { return board.Deliverable{Ref: ref, Kind: kind} }
	reports := []state.Report{
		{CreatedAt: "2026-10-20T10:00:00Z", Body: "Delivered: /out/r1.md\nDelivered: https://github.com/a/b/pull/1"},
		{CreatedAt: "2026-10-20T10:00:01Z", Body: "Delivered: https://docs.example.com/r2"},
		{CreatedAt: "2026-10-20T10:00:03Z", Body: "Delivered: /out/s1.pdf"},
	}
	events := []state.Event{
		{At: "2026-10-20T10:00:01.5Z", Detail: "/out/s1.pdf"},
		{At: "2026-10-20T10:00:01.5Z", Detail: "not a deliverable"},
		{At: "2026-10-20T10:00:01.5Z", Detail: "https://docs.example.com/s2"},
		{At: "2026-10-20T10:00:04Z", Detail: "/out/s3.pdf"},
	}
	want := []board.Deliverable{d("/out/s3.pdf", "file"), d("/out/s1.pdf", "file"), d("https://docs.example.com/s2", "link"), d("https://docs.example.com/r2", "link"), d("https://github.com/a/b/pull/1", "PR"), d("/out/r1.md", "file")}
	if got := board.Newest(reports, events); !slices.Equal(got, want) {
		t.Fatalf("Newest = %v\nwant %v", got, want)
	}
	if got := board.Newest(nil, events[:3]); !slices.Equal(got, []board.Deliverable{d("https://docs.example.com/s2", "link"), d("/out/s1.pdf", "file")}) {
		t.Fatalf("supervisor only = %v", got)
	}
	if got := board.Newest(reports[:1], nil); !slices.Equal(got, []board.Deliverable{d("https://github.com/a/b/pull/1", "PR"), d("/out/r1.md", "file")}) {
		t.Fatalf("reports only = %v", got)
	}
	if got := board.Newest(nil, nil); got != nil {
		t.Fatalf("none = %v", got)
	}
}
