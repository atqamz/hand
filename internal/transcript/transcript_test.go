package transcript

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCalmKeepsFinalRepliesAndSubstantiveMidTurnText(t *testing.T) {
	cases := []struct {
		text  string
		final bool
		keep  bool
	}{
		{"ok", true, true},
		{"checking", false, false},
		{strings.Repeat("é", 240), false, true},
		{strings.Repeat("é", 239), false, false},
		{"a\nb", false, true},
		{"   " + strings.Repeat("x", 239) + "   ", false, false},
		{"  \n  ", true, false},
	}
	for _, c := range cases {
		if got := calm(c.text, c.final); got != c.keep {
			t.Fatalf("calm(%q, %v) = %v, want %v", c.text, c.final, got, c.keep)
		}
	}
}

func TestClassifyShowsHandsOwnInputsAsOneLine(t *testing.T) {
	digest := "[hand v1 wake]\nattempt.reported a1: r1 done\nattempt.quiet a1: turn ended\ndecision.answered d1: yes"
	var long strings.Builder
	long.WriteString("[hand v1 wake]")
	for range 60 {
		long.WriteString("\nattempt.blocked a1: q")
	}
	cases := []struct {
		in   string
		want Entry
	}{
		{digest, Entry{Role: "hand", Text: "wake: attempt.reported a1: r1 done; attempt.quiet a1: turn ended; decision.answered d1: yes"}},
		{"You are supervisor s3 of the Hand fleet demo. Follow AGENTS.md: run `hand orient` now.", Entry{Role: "hand", Text: "supervisor s3 started"}},
		{"[Request interrupted by user]", Entry{Role: "hand", Text: "interrupted"}},
		{"[hand v1 rollover] Your context holds 350k tokens. Write your handoff note.", Entry{Role: "hand", Text: "asked for a handoff note"}},
		{" hello ", Entry{Role: "operator", Text: "hello"}},
	}
	for _, c := range cases {
		if got, ok := classify(c.in); !ok || got != c.want {
			t.Fatalf("classify(%q) = %+v, %v", c.in, got, ok)
		}
	}
	got, ok := classify(long.String())
	if !ok || got.Role != "hand" || len([]rune(got.Text)) != 201 || !strings.HasSuffix(got.Text, "…") || !strings.HasPrefix(got.Text, "wake: attempt.blocked a1: q; ") {
		t.Fatalf("long digest = %q", got.Text)
	}
	if _, ok := classify("  \n "); ok {
		t.Fatal("blank text classified")
	}
}

func TestPastedContentIsUnwrapped(t *testing.T) {
	cases := []struct {
		in   string
		want Entry
	}{
		{"\n\n<pasted_content id=\"edd9\">\nUse English\nKeep it to five slides\n</pasted_content id=\"edd9\">\n", Entry{Role: "operator", Text: "Use English\nKeep it to five slides"}},
		{"<pasted_content id=\"a1\">\n[hand v1 wake]\ndecision.answered d1\nattempt.quiet a2: turn ended\n</pasted_content id=\"a1\">", Entry{Role: "hand", Text: "wake: decision.answered d1; attempt.quiet a2: turn ended"}},
		{"Look at this:\n\n<pasted_content id=\"b2\">\nline one\nline two\n</pasted_content id=\"b2\">", Entry{Role: "operator", Text: "Look at this:\n\nline one\nline two"}},
		{"<pasted_content id=\"c1\">\nfirst\n</pasted_content id=\"c1\">\nbetween\n<pasted_content id=\"c2\">\nsecond\n</pasted_content id=\"c2\">", Entry{Role: "operator", Text: "first\nbetween\nsecond"}},
		{"<pasted_content id=\"d1\">\nkept\n</pasted_content id=\"d9\">", Entry{Role: "operator", Text: "<pasted_content id=\"d1\">\nkept\n</pasted_content id=\"d9\">"}},
		{"<pasted_content id=\"e1\">\nnever closed", Entry{Role: "operator", Text: "<pasted_content id=\"e1\">\nnever closed"}},
		{"<pasted_content id=\"x y\">\nodd\n</pasted_content id=\"x y\">", Entry{Role: "operator", Text: "<pasted_content id=\"x y\">\nodd\n</pasted_content id=\"x y\">"}},
		{"<pasted_content id=\"f1\">\r\n[hand v1 wake]\r\ndecision.answered d1\r\n</pasted_content id=\"f1\">\r\n", Entry{Role: "hand", Text: "wake: decision.answered d1"}},
	}
	for _, c := range cases {
		if got, ok := classify(c.in); !ok || got != c.want {
			t.Errorf("classify(%q) = %+v, %v; want %+v", c.in, got, ok, c.want)
		}
	}
}

func TestUnwrapIsLinear(t *testing.T) {
	in := strings.Repeat("<pasted_content id=\"a\">\nx\n", 200<<10/26)
	start := time.Now()
	classify(in)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("classify of %d bytes took %v", len(in), d)
	}
}

const sessionUUID = "0f8fad5b-d9cb-469f-a165-70867728950e"

type trickleFile struct {
	openedFile
	delay time.Duration
}

func (f *trickleFile) Read(p []byte) (int, error) {
	time.Sleep(f.delay)
	if len(p) > 128 {
		p = p[:128]
	}
	return f.openedFile.Read(p)
}

func TestLatestHonorsADeadlineWhileWaitingForTheGate(t *testing.T) {
	home, _ := claudeHome(t, coldLine)
	r := &Reader{Paths: Paths{Claude: home}}
	l := r.session("claude:" + sessionUUID)
	l.gate <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.Latest(ctx, "claude", sessionUUID, "/fleets/demo", false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Latest = %v, want deadline exceeded", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Latest took %v", took)
	}
	<-l.gate
}

func TestLatestHonorsADeadlineInTheLineLoop(t *testing.T) {
	var body strings.Builder
	for range 200 {
		body.WriteString(`{"type":"user","timestamp":"2026-09-28T01:00:01Z","message":{"role":"user","content":"hello there"}}` + "\n")
	}
	home, path := claudeHome(t, body.String())
	previous := openFile
	openFile = func(name string) (openedFile, error) {
		f, err := previous(name)
		if err != nil || filepath.Base(name) != filepath.Base(path) {
			return f, err
		}
		return &trickleFile{openedFile: f, delay: 5 * time.Millisecond}, nil
	}
	t.Cleanup(func() { openFile = previous })
	r := &Reader{Paths: Paths{Claude: home}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.Latest(ctx, "claude", sessionUUID, "/fleets/demo", false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Latest = %v, want deadline exceeded", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Latest took %v", took)
	}
}

func TestReadStillIgnoresCancellation(t *testing.T) {
	home, _ := claudeHome(t, coldLine)
	r := &Reader{Paths: Paths{Claude: home}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Read(ctx, "claude", sessionUUID, "/fleets/demo"); err != nil {
		t.Fatalf("Read = %v, want its existing recovery behavior", err)
	}
}

func TestLatestKeepsANewerShortToolUseLine(t *testing.T) {
	body := strings.Join([]string{
		`{"type":"user","timestamp":"2026-09-28T01:00:01Z","message":{"role":"user","content":"run the tests"}}`,
		`{"type":"assistant","timestamp":"2026-09-28T01:00:02Z","message":{"id":"m1","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"I will check the failing test now."}]}}`,
		`{"type":"assistant","timestamp":"2026-09-28T01:00:03Z","message":{"id":"m2","role":"assistant","stop_reason":"tool_use","content":[{"type":"text","text":"Found the failure."}]}}`,
	}, "\n") + "\n"
	home, _ := claudeHome(t, body)
	r := &Reader{Paths: Paths{Claude: home}}
	got, err := r.Latest(context.Background(), "claude", sessionUUID, "/fleets/demo", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Found the failure." || got.At != "2026-09-28T01:00:03Z" {
		t.Fatalf("latest = %+v", got)
	}
	entries, err := r.Read(context.Background(), "claude", sessionUUID, "/fleets/demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Text == "Found the failure." {
			t.Fatalf("timeline kept the calm-filtered tool_use line: %+v", entries)
		}
	}
}

func TestLatestIsTheNewestWorkerSentence(t *testing.T) {
	body := strings.Join([]string{
		`{"type":"user","timestamp":"2026-09-28T01:00:01Z","message":{"role":"user","content":"run the tests"}}`,
		`{"type":"assistant","timestamp":"2026-09-28T01:00:02Z","message":{"id":"m1","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"Running the tests."}]}}`,
		`{"type":"user","timestamp":"2026-09-28T01:00:03Z","message":{"role":"user","content":"next"}}`,
		`{"type":"assistant","timestamp":"2026-09-28T01:00:04Z","message":{"id":"m2","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"Tests pass."}]}}`,
	}, "\n") + "\n"
	home, _ := claudeHome(t, body)
	r := &Reader{Paths: Paths{Claude: home}}
	got, err := r.Latest(context.Background(), "claude", sessionUUID, "/fleets/demo", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Tests pass." || got.At != "2026-09-28T01:00:04Z" || got.Role != "supervisor" {
		t.Fatalf("latest = %+v", got)
	}
}

func claudeHome(t *testing.T, body string) (string, string) {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "projects", "-fleets-demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, sessionUUID+".jsonl")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, path
}

func TestClaudeTranscriptIsCalm(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "claude-calm.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	home, _ := claudeHome(t, string(fixture))
	r := &Reader{Paths: Paths{Claude: home}}
	got, err := r.Read(context.Background(), "claude", sessionUUID, "/fleets/demo")
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Role: "hand", Text: "supervisor s1 started", At: "2026-09-28T01:00:00.000Z"},
		{Role: "supervisor", Text: "Found two tasks:\n- t1\n- t2", At: "2026-09-28T01:00:05.000Z"},
		{Role: "supervisor", Text: "Fleet oriented.", At: "2026-09-28T01:00:06.000Z"},
		{Role: "operator", Text: "Please look at t1.", At: "2026-09-28T01:00:10.000Z"},
		{Role: "hand", Text: "wake: attempt.reported a1: r1 done", At: "2026-09-28T01:00:12.000Z"},
		{Role: "operator", Text: "hello there", At: "2026-09-28T01:00:14.000Z"},
		{Role: "hand", Text: "context compacted", At: "2026-09-28T01:00:16.000Z"},
		{Role: "operator", Text: "Dispatch t2.", At: "2026-09-28T01:00:20.000Z"},
		{Role: "supervisor", Text: "On it, dispatching t2.", At: "2026-09-28T01:00:21.000Z"},
		{Role: "supervisor", Text: "Dispatched a2.", At: "2026-09-28T01:00:23.000Z"},
		{Role: "hand", Text: "wake: attempt.idle a1", At: "2026-09-28T01:00:30.000Z"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("entries =\n%+v\nwant\n%+v", got, want)
	}
}

func TestAPartialLineWaitsForItsEnd(t *testing.T) {
	line := func(ts, text string) string {
		return `{"type":"user","timestamp":"` + ts + `","message":{"role":"user","content":"` + text + `"}}` + "\n"
	}
	third := line("2026-09-28T01:00:03Z", "third")
	home, path := claudeHome(t, line("2026-09-28T01:00:01Z", "first")+line("2026-09-28T01:00:02Z", "second")+third[:20])
	r := &Reader{Paths: Paths{Claude: home}}
	ctx := context.Background()
	got, err := r.Read(ctx, "claude", sessionUUID, "/fleets/demo")
	if err != nil || len(got) != 2 {
		t.Fatalf("first read = %+v, %v", got, err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(third[20:]); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	got, err = r.Read(ctx, "claude", sessionUUID, "/fleets/demo")
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{}
	for _, e := range got {
		texts = append(texts, e.Text)
	}
	if !slices.Equal(texts, []string{"first", "second", "third"}) {
		t.Fatalf("second read = %q", texts)
	}
}

func TestUnknownAndUnreadableRecords(t *testing.T) {
	ctx := context.Background()
	home, _ := claudeHome(t, `{"type":"brand-new-kind","x":1}`+"\n"+`{"type":"user","timestamp":"t","message":{"role":"user","content":"hi"}}`+"\n")
	if got, err := (&Reader{Paths: Paths{Claude: home}}).Read(ctx, "claude", sessionUUID, "/f"); err != nil || len(got) != 1 || got[0].Text != "hi" {
		t.Fatalf("unknown record = %+v, %v", got, err)
	}
	home, _ = claudeHome(t, `{"foo":1}`+"\n"+`{"bar":2}`+"\n")
	if _, err := (&Reader{Paths: Paths{Claude: home}}).Read(ctx, "claude", sessionUUID, "/f"); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("unreadable err = %v", err)
	}
	empty := &Reader{Paths: Paths{Claude: t.TempDir()}}
	if _, err := empty.Read(ctx, "claude", sessionUUID, "/f"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("missing err = %v", err)
	}
	if _, err := empty.Read(ctx, "claude", "", "/f"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("empty sessionUUID err = %v", err)
	}
	if _, err := empty.Read(ctx, "claude", "../*", "/f"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("pattern sessionUUID err = %v", err)
	}
}

// follow reads through a 4 KiB bufio buffer, so a read asks for at most that;
// 64 KiB leaves room for a chunked reader while failing a whole-file load,
// and both fixtures are over 24 MiB.
const maxRead = 64 << 10

type readCount struct {
	sizes []int
	total int64
}

func countReads(t *testing.T) *readCount {
	t.Helper()
	previous := openFile
	counts := &readCount{}
	openFile = func(name string) (openedFile, error) {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		return &countingFile{openedFile: f, counts: counts}, nil
	}
	t.Cleanup(func() { openFile = previous })
	return counts
}

type countingFile struct {
	openedFile
	counts *readCount
}

func (f *countingFile) Read(p []byte) (int, error) {
	n, err := f.openedFile.Read(p)
	f.counts.sizes = append(f.counts.sizes, len(p))
	f.counts.total += int64(n)
	return n, err
}

func (c *readCount) check(t *testing.T, parsed int64) {
	t.Helper()
	if len(c.sizes) == 0 {
		t.Fatal("reader made no read calls")
	}
	if largest := slices.Max(c.sizes); largest > maxRead {
		t.Fatalf("largest read asked for %d bytes, want at most %d", largest, maxRead)
	}
	if beyond := c.total - parsed; beyond > maxRead {
		t.Fatalf("read %d bytes, %d beyond the %d parsed (at most %d allowed)", c.total, beyond, parsed, maxRead)
	}
}

func TestFollowStreamsALargeFileLineByLine(t *testing.T) {
	const chunk, chunks = 16 << 10, 1536
	long := strings.Repeat("x", 1<<20)
	path := filepath.Join(t.TempDir(), "big.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	var complete int64
	write := func(s string) {
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < chunks; i++ {
		l := strings.Repeat("a", chunk) + "\n"
		write(l)
		complete += int64(len(l))
		if i == chunks/2 {
			write("\n  \n")
			complete += 4
			write(long + "\n")
			complete += int64(len(long)) + 1
		}
	}
	write(`{"partial":`)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	counts := countReads(t)
	var longest, lines int
	s := &session{offsets: map[string]int64{}}
	err = s.follow(context.Background(), openFile, path, func(l []byte) {
		lines++
		longest = max(longest, len(l))
	})
	if err != nil {
		t.Fatal(err)
	}
	if lines != chunks+1 || longest != len(long) || s.lines != lines {
		t.Fatalf("lines = %d (session %d), longest = %d", lines, s.lines, longest)
	}
	if s.offsets[path] != complete {
		t.Fatalf("offset = %d, want %d", s.offsets[path], complete)
	}
	counts.check(t, complete)
	f, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("1}\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	var rest []string
	if err := s.follow(context.Background(), openFile, path, func(l []byte) { rest = append(rest, string(l)) }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rest, []string{`{"partial":1}`}) || s.lines != lines+1 {
		t.Fatalf("resumed lines = %q, session lines = %d", rest, s.lines)
	}
}

func countGlobs(t *testing.T) *int {
	t.Helper()
	n := 0
	orig := globFiles
	globFiles = func(root, pattern string) ([]string, error) { n++; return orig(root, pattern) }
	t.Cleanup(func() { globFiles = orig })
	return &n
}

func stillClock(t *testing.T) {
	t.Helper()
	at := time.Now()
	clock = func() time.Time { return at }
	t.Cleanup(func() { clock = time.Now })
}

func TestClaudeFileIsGlobbedOnce(t *testing.T) {
	stillClock(t)
	home, path := claudeHome(t, `{"type":"user","timestamp":"t","message":{"role":"user","content":"hi"}}`+"\n")
	globs := countGlobs(t)
	r := &Reader{Paths: Paths{Claude: home}}
	ctx := context.Background()
	for range 5 {
		if _, err := r.Read(ctx, "claude", sessionUUID, "/f"); err != nil {
			t.Fatal(err)
		}
	}
	if *globs != 1 {
		t.Fatalf("globs = %d, want 1", *globs)
	}
	moved := filepath.Join(home, "projects", "-other")
	if err := os.MkdirAll(moved, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(moved, sessionUUID+".jsonl")); err != nil {
		t.Fatal(err)
	}
	got, err := r.Read(ctx, "claude", sessionUUID, "/f")
	if err != nil {
		t.Fatalf("moved file not found: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("entries after move = %d, want 1", len(got))
	}
	if *globs != 2 {
		t.Fatalf("globs = %d, want 2", *globs)
	}
}

func TestClaudeGoneSessionIsNotGlobbedWithinFloor(t *testing.T) {
	globs := countGlobs(t)
	globFirst = 50 * time.Millisecond
	t.Cleanup(func() { globFirst = time.Second })
	r := &Reader{Paths: Paths{Claude: t.TempDir()}}
	ctx := context.Background()
	for range 5 {
		if _, err := r.Read(ctx, "claude", sessionUUID, "/f"); !errors.Is(err, ErrNoSession) {
			t.Fatalf("err = %v", err)
		}
	}
	if *globs != 1 {
		t.Fatalf("globs = %d, want 1", *globs)
	}
	time.Sleep(60 * time.Millisecond)
	r.Read(ctx, "claude", sessionUUID, "/f")
	if *globs != 2 {
		t.Fatalf("globs after floor = %d, want 2", *globs)
	}
}

func TestClaudeVanishedFileResetsSessionBeforeReappearing(t *testing.T) {
	home, path := claudeHome(t, `{"type":"user","timestamp":"t","message":{"role":"user","content":"hi"}}`+"\n")
	globFirst = 50 * time.Millisecond
	t.Cleanup(func() { globFirst = time.Second })
	r := &Reader{Paths: Paths{Claude: home}}
	ctx := context.Background()
	if _, err := r.Read(ctx, "claude", sessionUUID, "/f"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(ctx, "claude", sessionUUID, "/f"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("err = %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	other := filepath.Join(home, "projects", "-other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, sessionUUID+".jsonl"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := r.Read(ctx, "claude", sessionUUID, "/f")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("entries = %d, want 1", len(got))
	}
}
