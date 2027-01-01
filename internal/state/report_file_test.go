package state

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func fileSum(n int) string {
	s := strconv.Itoa(n)
	return strings.Repeat("0", 64-len(s)) + s
}

type fileHost struct {
	s       *Store
	runner  Runner
	attempt Attempt
	seq     int64
}

func newFileHost(t *testing.T) *fileHost {
	t.Helper()
	s, _ := openTest(t)
	ctx := context.Background()
	task := activeTask(t, s)
	r, err := s.AddRunner(ctx, "laptop", runnerLogin, hashA)
	if err != nil {
		t.Fatal(err)
	}
	spec := claudeSpec
	spec.TaskID, spec.RunnerID = task.ID, r.ID
	a, err := s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if a, err = s.AttemptRunning(ctx, a.ID, Terminal{PID: 1}); err != nil {
		t.Fatal(err)
	}
	return &fileHost{s: s, runner: r, attempt: a}
}

func (h *fileHost) report(t *testing.T, body string, files ...ItemFile) (Report, []ReportFile) {
	t.Helper()
	ctx := context.Background()
	h.seq++
	res, err := h.s.ApplyRunnerBatch(ctx, h.runner.ID, []RunnerItem{{Seq: h.seq, Kind: "report", Attempt: h.attempt.ID, Status: ReportProgress, Body: body, Files: files}})
	if err != nil || res.Applied != 1 {
		t.Fatalf("batch = %+v, %v", res, err)
	}
	rep, err := h.s.Report(ctx, h.seq)
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.s.ReportFiles(ctx, rep.ID)
	if err != nil {
		t.Fatal(err)
	}
	return rep, got
}

func TestTheFilesThatAReportNames(t *testing.T) {
	on := []string{"/r/a.png", "/r/b.png", "/r/my pic.png", "/r/a.png (1).png", "/my home/r/a.png", `C:\my home\a.PNG`, "/r/my note.md", "/o'neil/a.png"}
	for _, c := range []struct {
		body           string
		named, unclear []string
	}{
		{body: "See /r/a.png, /r/b.png and /r/note.md.", named: []string{"/r/a.png", "/r/b.png"}},
		{body: "![the window](/r/my pic.png) is new", named: []string{"/r/my pic.png"}},
		{body: "`/r/my pic.png` and \"/r/a.png\"", named: []string{"/r/my pic.png", "/r/a.png"}},
		{body: "See /r/my pic.png and /r/a.png (1).png.", named: []string{"/r/my pic.png", "/r/a.png (1).png"}},
		{body: "![](/my home/r/a.png)", named: []string{"/my home/r/a.png"}},
		{body: "See /my home/r/a.png.", named: []string{"/my home/r/a.png"}},
		{body: `See C:\my home\a.PNG.`, named: []string{`C:\my home\a.PNG`}},
		{body: "See '/o'neil/a.png'", named: []string{"/o'neil/a.png"}},
		{body: "Delivered: `/r/my note.md`", named: []string{"/r/my note.md"}},
		{body: "See /r/none.png", named: []string{"/r/none.png"}},
		{body: "See `/r/no pic.png`\nand /my home/r/none.png.", unclear: []string{"/r/no pic.png", "/my home/r/none.png"}},
		{body: "Delivered: `/r/my note.md` (new)", unclear: []string{"/r/my note.md` (new)"}},
		{body: "`/r/note.md` and [the log](/r/log.md) describe icon.png\nand /usr/share\nhas icon.png"},
	} {
		named, unclear := NamedFiles(c.body, func(p string) bool { return slices.Contains(on, p) })
		if !slices.Equal(named, c.named) || !slices.Equal(unclear, c.unclear) {
			t.Errorf("%q names %q and leaves %q, want %q and %q", c.body, named, unclear, c.named, c.unclear)
		}
	}
}

func TestTheHostChoosesWhereARunnersFileLies(t *testing.T) {
	h := newFileHost(t)
	sources := []string{"/r/reports/t1/Note.md", "/r/reports/t1/x/note.MD", `C:\r\reports\t1\con.txt`, "/r/../../etc/passwd", "/r/reports/t1/." + fileSum(1) + ".part"}
	body := "See " + sources[0] + ", and " + sources[0] + "x.\nDelivered: " + strings.Join(sources[1:], "\nDelivered: ")
	files := make([]ItemFile, len(sources))
	for i, source := range sources {
		files[i] = ItemFile{Path: source, Size: 5, SHA256: fileSum(i + 1)}
	}
	rep, got := h.report(t, body, files...)
	names := map[string]bool{}
	for i, f := range got {
		dir, name := f.Place[:strings.LastIndex(f.Place, "/")+1], strings.ToLower(f.Place[strings.LastIndex(f.Place, "/")+1:])
		if f.State != FileWaiting || dir != "reports/t1/a1/" || names[name] || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "con.") {
			t.Errorf("file %d = %+v", i, f)
		}
		names[name] = true
		if !strings.Contains(rep.Body, filepath.Join(h.s.home, filepath.FromSlash(f.Place))) {
			t.Errorf("the body does not name %s: %q", f.Place, rep.Body)
		}
	}
	if len(got) != len(sources) || !strings.Contains(rep.Body, sources[0]+"x.") {
		t.Fatalf("files = %+v, body %q", got, rep.Body)
	}

	const longer = "/r/reports/t1/Note.md b.txt"
	rep, _ = h.report(t, "Delivered: "+sources[0]+"\nDelivered: "+longer, files[0], ItemFile{Path: longer, Why: "it is a link"})
	if !strings.Contains(rep.Body, "\nDelivered: "+longer+"\n") || strings.Count(rep.Body, sources[0]) != 2 {
		t.Errorf("a path that only starts like a taken one is not left as it was: %q", rep.Body)
	}

	_, again := h.report(t, "Delivered: /r/reports/t1/renamed.md", ItemFile{Path: "/r/reports/t1/renamed.md", Size: 5, SHA256: fileSum(1)})
	if len(again) != 1 || again[0].Place != got[0].Place {
		t.Fatalf("the same content again = %+v, want it in %s", again, got[0].Place)
	}
}

func TestTheHostLeavesOutWhatARunnerMayNotSend(t *testing.T) {
	const source = "/r/reports/t1/note.md"
	many := func(n int, size int64, from int) (body string, files []ItemFile) {
		for i := range n {
			p := "/r/reports/t1/" + strconv.Itoa(from+i) + ".md"
			body += "\nDelivered: " + p
			files = append(files, ItemFile{Path: p, Size: size, SHA256: fileSum(from + i)})
		}
		return body, files
	}
	for _, c := range []struct {
		name, want string
		taken      int
		earlier    int
		size       int64
		body       string
		files      []ItemFile
	}{
		{name: "not named", want: "that the report does not name", body: "nothing", files: []ItemFile{{Path: source, Size: 1, SHA256: fileSum(1)}}},
		{name: "relative", want: "that the report does not name", body: "Delivered: note.md", files: []ItemFile{{Path: "note.md", Size: 1, SHA256: fileSum(1)}}},
		{name: "bad hash", want: "no readable size and hash", body: source, files: []ItemFile{{Path: source, Size: 1, SHA256: "../../x"}}},
		{name: "negative size", want: "no readable size and hash", body: source, files: []ItemFile{{Path: source, Size: -1, SHA256: fileSum(1)}}},
		{name: "too large", want: "larger than 32 MiB", body: source, files: []ItemFile{{Path: source, Size: MaxReportFile + 1, SHA256: fileSum(1)}}},
		{name: "left out by the runner", want: source + " stayed on runner laptop: it is a link", body: source, files: []ItemFile{{Path: source, Why: "it is a link"}}},
		{name: "too many in a report", want: "at most 20 files", taken: 20, size: 1},
		{name: "too large together", want: "one report are at most 64 MiB", taken: 2, size: 30 << 20},
		{name: "too many in an attempt", want: "an attempt carries at most 200 files", earlier: 10, size: 1},
		{name: "attempt too large", want: "one attempt are at most 256 MiB", earlier: 4, size: 32 << 20},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newFileHost(t)
			each := MaxReportFiles
			if c.size > 1 {
				each = 2
			}
			for i := range c.earlier {
				body, files := many(each, c.size, 1000*(i+1))
				if _, got := h.report(t, body, files...); slices.ContainsFunc(got, func(f ReportFile) bool { return f.State != FileWaiting }) {
					t.Fatalf("earlier report %d = %+v", i, got)
				}
			}
			switch {
			case c.earlier > 0:
				c.body, c.files = many(1, c.size, 1)
			case c.size > 0:
				c.body, c.files = many(c.taken+1, c.size, 1)
			}
			rep, got := h.report(t, c.body, c.files...)
			if len(got) != c.taken+1 || got[c.taken].State != FileLeftOut || got[c.taken].Place != "" {
				t.Fatalf("files = %+v", got)
			}
			if !strings.Contains(rep.Body, "Not on this machine: ") || !strings.Contains(rep.Body, c.want) {
				t.Errorf("body = %q, want it to say %q", rep.Body, c.want)
			}
			waiting, err := h.s.WaitingFiles(context.Background(), 0)
			if err != nil || len(waiting) != c.taken+c.earlier*each {
				t.Errorf("%d files wait, %v; want %d", len(waiting), err, c.taken+c.earlier*each)
			}
		})
	}
}

func TestAFileThatNeverArrivesIsSaidInItsReport(t *testing.T) {
	ctx := context.Background()
	h := newFileHost(t)
	for n := 1; n <= 3; n++ {
		p := "/r/reports/t1/" + strconv.Itoa(n) + ".md"
		h.report(t, "Delivered: "+p, ItemFile{Path: p, Size: 1, SHA256: fileSum(n)})
	}
	if n, err := h.s.SettleFile(ctx, h.attempt.ID, fileSum(1), ""); err != nil || n != 1 {
		t.Fatalf("arrived: %d, %v", n, err)
	}
	if n, err := h.s.SettleFile(ctx, h.attempt.ID, fileSum(1), "late"); err != nil || n != 0 {
		t.Fatalf("settled twice: %d, %v", n, err)
	}
	if _, err := h.s.SettleFile(ctx, h.attempt.ID, fileSum(2), "its copy arrived damaged twice"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := h.s.RemoveRunner(ctx, h.runner.ID); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{1: "", 2: "arrived damaged twice", 3: "the runner was removed before the file arrived"} {
		rep, err := h.s.Report(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if lost := strings.Contains(rep.Body, "Not on this machine: "); lost != (want != "") || !strings.Contains(rep.Body, want) {
			t.Errorf("r%d = %q, want %q", id, rep.Body, want)
		}
	}
	want := []string{
		"report.file_arrived r1 1.md",
		"report.file_left_out r2 2.md: its copy arrived damaged twice",
		"report.file_left_out r3 3.md: the runner was removed before the file arrived",
	}
	if got := runnerKinds(t, h.s, "report.file_arrived", "report.file_left_out"); !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
}
