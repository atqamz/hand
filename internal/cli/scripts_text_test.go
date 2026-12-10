package cli

import (
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestScriptsTextKeepsOneRowThatFitsWithoutMore(t *testing.T) {
	t.Parallel()
	entry := state.ScriptEntry{Path: "/a/x.sh", Usage: "run", State: state.ScriptFile}
	row := "\n- /a/x.sh — run"
	got := scriptsText([]state.ScriptEntry{entry}, "app", len(scriptsHeader)+len(row))
	if got != scriptsHeader+row {
		t.Fatalf("scriptsText = %q, want the one row without More", got)
	}
}

func TestScriptsTextDropsAListThatCannotCarryMore(t *testing.T) {
	t.Parallel()
	entries := []state.ScriptEntry{
		{Path: "/a/x.sh", Usage: "run", State: state.ScriptFile},
		{Path: "/a/y.sh", Usage: "run", State: state.ScriptFile},
	}
	row := "\n- /a/x.sh — run"
	if got := scriptsText(entries, "app", len(scriptsHeader)+len(row)); got != "" {
		t.Fatalf("scriptsText = %q, want no block when More cannot fit", got)
	}
}
