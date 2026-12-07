package board_test

import (
	"testing"

	"github.com/atqamz/hand/internal/state"
)

const newTab = `target="_blank" rel="noopener"`

func TestTheTimelineKeepsOutsideLinksInANewTab(t *testing.T) {
	fx := newFixture(t)
	fx.supervisor(t, state.AttemptRunning, "gen-1")
	claudeLog(t, fx, []string{
		userRecord(`[hand v1 wake]\ndecision.answered d1`),
		reply("started t1, see [the PR](https://github.com/a/b/pull/1)"),
	})
	tl := region(get(t, fx.handler(), "/"), "timeline")
	contains(t, "timeline", tl,
		`decision answered d1`,
		`started t1, see`,
		`<a href="https://github.com/a/b/pull/1" target="_blank" rel="noopener noreferrer">the PR</a>`)
	lacks(t, "timeline", tl, `class="ref"`, "/ref/")
}

func TestOutsideLinksCarryACornerMark(t *testing.T) {
	css := asset(t, "board.css")
	contains(t, "board.css", css, `a.badge[data-tone=link][target=_blank]::after,.md a[target=_blank]:not(.ref,.path)::after{content:"";display:inline-block;width:5px;height:5px;margin:0 1px 0 var(--space-4);border-top:1.5px solid currentColor;border-right:1.5px solid currentColor;vertical-align:.3em;opacity:.7}`)
	lacks(t, "board.css", css, "a.ref[target=_blank]::after")
}

func TestPathLinksCarryNoCornerMark(t *testing.T) {
	css := asset(t, "board.css")
	contains(t, "board.css", css, `.md a[target=_blank]:not(.ref,.path)::after{`)
	lacks(t, "board.css", css, "a.path::after", "a.path[target=_blank]::after")
}
