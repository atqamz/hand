package board

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
)

type timelineStreamMirror struct {
	client map[string]string
	s      *apiStream
	label  string
}

func timelineStreamPage(log []APIEntry, w int) APITimeline {
	start := max(0, len(log)-w)
	entries := make([]APIEntry, 0, len(log)-start)
	for i := len(log) - 1; i >= start; i-- {
		entries = append(entries, log[i])
	}
	return APITimeline{Older: start, Entries: entries}
}

func (m *timelineStreamMirror) page(t *testing.T, step int, log []APIEntry, w int) {
	t.Helper()
	tl := timelineStreamPage(log, w)
	ev, _ := m.s.timeline(tl)
	if ev.Snapshot {
		m.client = map[string]string{}
	}
	for _, key := range ev.Drop {
		delete(m.client, key)
	}
	for _, e := range ev.Entries {
		m.client[e.Key] = e.Text
	}
	m.s.started = true
	page := tl.Entries
	for _, e := range apiKeyed(page) {
		if got, ok := m.client[e.Key]; !ok || got != e.Text {
			t.Fatalf("%sstep %d: page entry %q is not at key %s (client has %q, ok %v) (page %s)", m.label, step, e.Text, e.Key, got, ok, timelineStreamPageText(page))
		}
	}
	seen := map[string]string{}
	keys := make([]string, 0, len(m.client))
	for key := range m.client {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		text := m.client[key]
		if other, ok := seen[text]; ok {
			t.Fatalf("%sstep %d: entry %q shown twice, as %s and %s (page %s)", m.label, step, text, other, key, timelineStreamPageText(page))
		}
		seen[text] = key
	}
}

func timelineStreamPageText(page []APIEntry) string {
	names := make([]string, 0, len(page))
	for _, e := range page {
		names = append(names, fmt.Sprintf("%s at %s", e.Text, e.At[11:19]))
	}
	return "[" + strings.Join(names, ", ") + "]"
}

func timelineStreamMirrors(t *testing.T, intn func(int) int, label string) {
	t.Helper()
	w := 1 + intn(6)
	steps := 1 + intn(12)
	m := &timelineStreamMirror{client: map[string]string{}, s: &apiStream{entries: map[string]apiSent{}}, label: label}
	base := time.Date(2026, 11, 1, 5, 0, 0, 0, time.UTC)
	var log []APIEntry
	next := 1
	for step := 0; step < steps; step++ {
		at := base.Add(time.Duration(step) * time.Second).Format(time.RFC3339)
		count := 1 + intn(3)
		for i := 0; i < count; i++ {
			role := "hand"
			if intn(2) == 1 {
				role = "operator"
			}
			log = append(log, APIEntry{Role: role, At: at, Text: fmt.Sprintf("t%d", next)})
			next++
		}
		m.page(t, step, log, w)
	}
}

func TestTheTimelineStreamMirrorsThePage(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := range 500 {
		timelineStreamMirrors(t, r.Intn, fmt.Sprintf("log-%d: ", i))
	}
}

type timelineStreamBytes struct {
	b []byte
	i int
}

func (r *timelineStreamBytes) intn(n int) int {
	if len(r.b) == 0 {
		return 0
	}
	v := int(r.b[r.i%len(r.b)])
	r.i++
	return v % n
}

func FuzzTheTimelineStreamMirrorsThePage(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0, 1, 2, 3, 4, 5})
	f.Fuzz(func(t *testing.T, b []byte) {
		timelineStreamMirrors(t, (&timelineStreamBytes{b: b}).intn, "")
	})
}
