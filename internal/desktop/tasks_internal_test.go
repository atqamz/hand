package desktop

import (
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/egoist/mygo/ui"
)

var severityTone = map[string]string{
	"blocked": "fail", "worker": "fail", "failure": "fail", "unreachable": "fail", "resume": "fail",
	"limited": "wait", "nosup": "wait", "stalled": "wait", "decision": "wait",
	"report": "neutral", "kept": "neutral", "artifacts": "neutral", "quiet": "neutral",
}

func TestATaskStateTakesTheBoardsToneAndIcon(t *testing.T) {
	cases := []struct {
		state, icon string
	}{
		{"waiting", "wait"},
		{"decision", "decision"},
		{"report", "report"},
		{"limited", "wait"},
		{"stalled", "wait"},
		{"pending", "wait"},
		{"wait", "wait"},
		{"failing", "failed"},
		{"running", "working"},
		{"idle", "idle"},
		{"passing", "done"},
		{"", "idle"},
		{"unknown", "idle"},
	}
	for _, dark := range []bool{false, true} {
		p := paletteFor(dark)
		want := map[string]struct {
			icon  string
			color ui.Color
		}{
			"waiting":  {"wait", p.decision},
			"decision": {"decision", p.decision},
			"report":   {"report", p.neutral},
			"limited":  {"wait", p.wait},
			"stalled":  {"wait", p.wait},
			"pending":  {"wait", p.wait},
			"wait":     {"wait", p.wait},
			"failing":  {"failed", p.fail},
			"running":  {"working", p.accent},
			"idle":     {"idle", p.neutral},
			"passing":  {"done", p.pass},
			"":         {"idle", p.neutral},
			"unknown":  {"idle", p.neutral},
		}
		for _, tc := range cases {
			if got := stateIconName(tc.state); got != want[tc.state].icon {
				t.Errorf("dark=%v: state %q draws the %q icon, want %q", dark, tc.state, got, want[tc.state].icon)
			}
			if got := stateColor(tc.state, p); got != want[tc.state].color {
				t.Errorf("dark=%v: state %q is tinted %v, want the tone's %v", dark, tc.state, got, want[tc.state].color)
			}
			word := stateWord(tc.state)
			if tc.state != "" && word != tc.state {
				t.Errorf("dark=%v: state %q says %q, want the Board's word", dark, tc.state, word)
			}
			if tc.state == "" && word != "idle" {
				t.Errorf("dark=%v: no state says %q, want idle", dark, word)
			}
		}
	}
}

func TestTaskProjectKeepsTwentyFourCharacters(t *testing.T) {
	cases := []struct{ in, want string }{
		{"web", "web"},
		{strings.Repeat("a", 24), strings.Repeat("a", 24)},
		{strings.Repeat("a", 25), strings.Repeat("a", 23) + "…"},
		{strings.Repeat("é", 25), strings.Repeat("é", 23) + "…"},
	}
	for _, tc := range cases {
		if got := taskProject(tc.in); got != tc.want {
			t.Errorf("taskProject(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestATaskRowIsDrawnFromItsStatus(t *testing.T) {
	cases := []struct {
		status, state, word, icon string
	}{
		{"abandoned", "idle", "abandoned", "close"},
		{"abandoned", "failing", "abandoned", "close"},
		{"inbox", "idle", "inbox", "idle"},
		{"inbox", "waiting", "inbox", "idle"},
		{"done", "idle", "done", "done"},
		{"done", "failing", "done", "done"},
		{"active", "waiting", "waiting", "wait"},
		{"active", "running", "running", "working"},
		{"active", "failing", "failing", "failed"},
		{"active", "", "", "idle"},
	}
	for _, tc := range cases {
		state := taskState(TaskRow{Status: tc.status, State: tc.state})
		if state != tc.word {
			t.Errorf("status %q state %q is drawn as %q, want %q", tc.status, tc.state, state, tc.word)
		}
		if got := stateIconName(state); got != tc.icon {
			t.Errorf("status %q state %q draws the %q icon, want %q", tc.status, tc.state, got, tc.icon)
		}
	}
}

func TestEveryNeedKindAndWaitingStateDrawsItsSign(t *testing.T) {
	need := func(kind string) string { return needState(Need{Kind: kind, Tone: severityTone[kind]}) }
	link := func(l string) string {
		return linkFor(sidecar.ClientStatus{State: sidecar.Ready, Link: l}, "").icon
	}
	for _, tc := range []struct{ name, state, sign string }{
		{"blocked need", need("blocked"), kit.SignBlocked},
		{"worker need", need("worker"), kit.SignBlocked},
		{"failure need", need("failure"), kit.SignFailed},
		{"unreachable need", need("unreachable"), kit.SignFailed},
		{"resume need", need("resume"), kit.SignFailed},
		{"decision need", need("decision"), kit.SignDecision},
		{"report need", need("report"), kit.SignReport},
		{"kept need", need("kept"), kit.SignReport},
		{"artifacts need", need("artifacts"), kit.SignReport},
		{"nosup need", need("nosup"), kit.SignNosup},
		{"limited need", need("limited"), kit.SignWait},
		{"stalled need", need("stalled"), kit.SignWait},
		{"quiet need", need("quiet"), kit.SignIdle},
		{"supervisor limited", "limited", kit.SignWait},
		{"host busy", link(sidecar.Busy), kit.SignWait},
		{"board not running", link(sidecar.BoardDown), kit.SignWait},
		{"skill pending", skillResultTone("pending"), kit.SignWait},
		{"skill behind", skillTone(Skill{Managed: true, State: "behind"}), kit.SignWait},
		{"skill edited", skillTone(Skill{Managed: true, State: "edited"}), kit.SignWait},
		{"skill in review", skillResultTone("review"), kit.SignWait},
	} {
		if got := stateIconName(tc.state); got != tc.sign {
			t.Errorf("%s draws the %q sign, want %q", tc.name, got, tc.sign)
		}
		for _, dark := range []bool{false, true} {
			k := kit.ColorsFor(dark)
			if tc.sign == kit.SignWait && signColor(tc.state, k) != k.Wait {
				t.Errorf("dark=%v: %s is tinted %v, want amber %v", dark, tc.name, signColor(tc.state, k), k.Wait)
			}
		}
	}
}

func TestAWaitingTaskShowsOnlyADecisionThatIsKnown(t *testing.T) {
	decision, report := Need{Kind: "decision", Task: "t1"}, Need{Kind: "report", Task: "t1"}
	for _, tc := range []struct {
		name       string
		needs      []Need
		decisions  int
		sign, word string
	}{
		{"needs not loaded", nil, 0, "wait", "waiting"},
		{"only another task's needs", []Need{{Kind: "decision", Task: "t2"}, {Kind: "report", Task: "t2"}}, 0, "wait", "waiting"},
		{"an unread report", []Need{report}, 0, "report", "report"},
		{"an open decision", []Need{decision}, 0, "decision", "decision"},
		{"a report listed before a decision", []Need{report, decision}, 0, "decision", "decision"},
		{"a search row with a decision", nil, 1, "decision", "decision"},
	} {
		a := &App{}
		a.Status.Needs.Items = tc.needs
		sign, word := a.taskSign(TaskRow{Ref: "t1", Status: "active", State: "waiting"}, tc.decisions)
		if sign != tc.sign || word != tc.word {
			t.Errorf("%s: sign %q and word %q, want %q and %q", tc.name, sign, word, tc.sign, tc.word)
		}
	}
}
