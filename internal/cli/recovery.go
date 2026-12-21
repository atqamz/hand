package cli

import (
	"strings"
	"time"

	"github.com/atqamz/hand/internal/state"
)

const recoveryCheck = "Before repeating a step that changes something outside the worktree (push, comment, deploy, upload), check whether it already happened."

const recoveryLastRunes = 160

func recoveryNote(what, endedAt string, last state.Event, found bool) string {
	at := endedAt
	if t, err := time.Parse(time.RFC3339Nano, endedAt); err == nil {
		at = t.UTC().Format(time.RFC3339)
	}
	note := "Recovery note: " + what + " ended during a turn at " + at
	if found {
		detail := []rune(oneLine(last.Kind + " " + last.Detail))
		if len(detail) > recoveryLastRunes {
			detail = append(detail[:recoveryLastRunes], '…')
		}
		note += "; its last event was " + string(detail)
	}
	return strings.TrimRight(note, ".") + ". " + recoveryCheck
}
