package desktop

import (
	"strconv"
	"testing"
)

func TestAFlushWritesTheDraftQueuedJustBeforeIt(t *testing.T) {
	const fleet = "f0123456789ab"
	w := newDraftWriter(Drafts{Dir: t.TempDir()}, func(string, string, error) {}, false)
	for i := range 200 {
		w.Flush()
		text := strconv.Itoa(i)
		w.mu.Lock()
		w.next[fleet] = text
		w.mu.Unlock()
		w.Flush()
		if got := w.drafts.Load(fleet); got != text {
			t.Fatalf("flush %d was answered with %q written, want %q", i, got, text)
		}
	}
}
