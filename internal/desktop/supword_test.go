package desktop_test

import (
	"errors"
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

type wordCase struct {
	name   string
	word   string
	sup    func(*desktop.Supervisor)
	status func(*desktop.Status)
	need   string
	open   string
}

func running(sup *desktop.Supervisor) { sup.Status, sup.Live, sup.Resumable = "running", true, false }

func wordCases() []wordCase {
	limited := desktop.Need{Kind: "limited", Ref: "s1", Title: "Usage limit reached", Word: "LIMITED", Tone: "wait"}
	resume := desktop.Need{Kind: "resume", Ref: "s1", Title: "The supervisor stopped unexpectedly", Word: "INTERRUPTED", Tone: "fail"}
	return []wordCase{
		{name: "working", word: "working", sup: running, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "working", "working", "working"
		}},
		{name: "idle", word: "ready", sup: running, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "ready", "ready", "ready"
		}},
		{name: "blocked", word: "blocked", sup: func(sup *desktop.Supervisor) {
			running(sup)
			sup.Blocked = true
			sup.Keys = &desktop.Keys{Revision: 6, Digest: screenDigest, Pressed: 2}
		}, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "blocked", "failing", "blocked"
			s.Needs.Items = append([]desktop.Need{{Kind: "blocked", Ref: "s1", Word: "BLOCKED", Tone: "fail"}}, s.Needs.Items...)
		}, need: "blocked", open: "Blocked · s1"},
		{name: "decision open", word: "working", sup: running, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "working", "working", "working"
			s.Needs.Items = append([]desktop.Need{{Kind: "decision", Ref: "d1", Task: "t1", Title: "Keep the old cookie name?", Word: "DECISION", Tone: "wait", Decision: "d1"}}, slices.DeleteFunc(slices.Clone(s.Needs.Items), func(n desktop.Need) bool { return n.Kind == "decision" && n.Ref == "d1" })...)
		}},
		{name: "limited", word: "limited", sup: running, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "ready", "ready", "ready"
			s.Needs.Items = append([]desktop.Need{limited}, s.Needs.Items...)
		}, need: "limited"},
		{name: "held", word: "held", sup: func(sup *desktop.Supervisor) { running(sup); sup.Held = true }, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "blocked", "failing", "held"
		}},
		{name: "unreachable", word: "unreachable", sup: running, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "none", "failing", "unreachable"
		}},
		{name: "starting", word: "starting", sup: func(sup *desktop.Supervisor) { sup.Status, sup.Live = "launching", true }, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "none", "neutral", "starting"
		}},
		{name: "stopped", word: "stopped", sup: func(sup *desktop.Supervisor) { sup.Status, sup.Live, sup.Resumable = "stopped", false, true }, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "none", "neutral", "stopped"
		}},
		{name: "exited", word: "exited", sup: func(sup *desktop.Supervisor) { sup.Status, sup.Live, sup.Resumable = "exited", false, true }, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "none", "failing", "exited"
			s.Needs.Items = append([]desktop.Need{resume}, s.Needs.Items...)
		}, need: "resume", open: resume.Title},
		{name: "interrupted", word: "interrupted", sup: func(sup *desktop.Supervisor) { sup.Status, sup.Live, sup.Resumable = "interrupted", false, true }, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "none", "failing", "interrupted"
			s.Needs.Items = append([]desktop.Need{resume}, s.Needs.Items...)
		}, need: "resume", open: resume.Title},
		{name: "held after two crashes", word: "held", sup: func(sup *desktop.Supervisor) {
			sup.Status, sup.Live, sup.Resumable, sup.ResumeHold = "interrupted", false, true, "ended twice within 30 minutes without a finished turn"
		}, status: func(s *desktop.Status) {
			s.AgentState, s.Pill, s.Line = "none", "failing", "held"
			s.Needs.Items = append([]desktop.Need{resume}, s.Needs.Items...)
		}, need: "resume", open: resume.Title},
		{name: "no supervisor", word: "no supervisor", status: func(s *desktop.Status) {
			s.Supervisor, s.AgentState, s.Pill, s.Line = nil, "none", "neutral", "no supervisor"
		}},
	}
}

func (c wordCase) fixture(t *testing.T) *fixture {
	f := goldenFixture(t)
	st := f.status[fleetID]
	if c.sup != nil {
		sup := *st.Supervisor
		sup.Blocked, sup.Held, sup.Keys, sup.Ask = false, false, nil, nil
		c.sup(&sup)
		st.Supervisor = &sup
	}
	st.Needs.Items = slices.DeleteFunc(slices.Clone(st.Needs.Items), func(n desktop.Need) bool {
		return n.Kind == "blocked" || n.Kind == "limited" || n.Kind == "resume"
	})
	c.status(&st)
	st.Needs.Waiting = len(st.Needs.Items)
	f.status[fleetID] = st
	return f
}

func TestEverySurfaceShowsTheSupervisorsOneStateWord(t *testing.T) {
	all := []string{"working", "ready", "blocked", "limited", "held", "unreachable", "starting", "stopped", "interrupted", "exited", "no supervisor", "failing", "idle"}
	for _, c := range wordCases() {
		t.Run(c.name, func(t *testing.T) {
			f := c.fixture(t)
			if got := desktop.SupervisorWord(f.status[fleetID]); got != c.word {
				t.Fatalf("supervisorWord = %q, want %q", got, c.word)
			}
			for _, dark := range []bool{false, true} {
				tt := sized(t, newApp(t, f), windowWidth, windowHeight, dark)
				var got []string
				for _, text := range tt.Texts() {
					if slices.Contains(all, text) {
						got = append(got, text)
					}
				}
				if want := []string{c.word}; !slices.Equal(got, want) {
					t.Errorf("dark=%v: state words on screen %q, want %q", dark, got, c.word)
				}
				if c.need != "" {
					head := "1 " + c.word
					if n := countExact(tt, head); n != 1 {
						t.Errorf("dark=%v: the rail count %q is shown %d times, want once", dark, head, n)
					}
				}
				if c.open != "" {
					badge := strings.ToUpper(c.word)
					if countExact(tt, badge) == 0 {
						click(t, tt, c.open)
					}
					n := 0
					for _, text := range tt.Texts() {
						if text == badge || strings.HasPrefix(text, badge+" ") {
							n++
						}
					}
					if n != 2 {
						t.Errorf("dark=%v: the word %q is shown %d times, want once on the list row and once on the open card", dark, badge, n)
					}
				}
				working := slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.HasSuffix(s, "since the turn began") })
				if (c.word == "working") != working {
					t.Errorf("dark=%v: the working line is shown %v in state %q", dark, working, c.word)
				}
			}
		})
	}
}

func countExact(tt interface{ Texts() []string }, want string) int {
	n := 0
	for _, text := range tt.Texts() {
		if text == want {
			n++
		}
	}
	return n
}

func TestAnUnreadStatusShowsNoStateWord(t *testing.T) {
	f := wordCases()[2].fixture(t)
	app := newApp(t, f)
	f.fail = errors.New("the status read failed")
	app.Refresh()
	tt := sized(t, app, windowWidth, windowHeight, false)
	mustText(t, tt, "unknown")
	for _, word := range []string{"blocked", "failing", "ready"} {
		if countExact(tt, word) != 0 {
			t.Errorf("the unread status shows the word %q in %q", word, tt.Texts())
		}
	}
}

func TestAWorkersLimitKeepsItsOwnWord(t *testing.T) {
	f := wordCases()[0].fixture(t)
	st := f.status[fleetID]
	st.Needs.Items = append([]desktop.Need{{Kind: "limited", Ref: "a2", Task: "t2", Title: "Usage limit", Word: "LIMITED", Tone: "wait"}}, st.Needs.Items...)
	f.status[fleetID] = st
	tt := sized(t, newApp(t, f), windowWidth, windowHeight, false)
	if n := countExact(tt, "1 limited"); n != 1 {
		t.Errorf("the worker's limit count is shown %d times, want once", n)
	}
	if n := countExact(tt, "Working"); n != 1 {
		t.Errorf("Working is shown %d times, want only the Conversation dot", n)
	}
	if n := countExact(tt, "limited"); n != 0 {
		t.Errorf("the worker's limit puts limited on the supervisor %d times", n)
	}
	if n := countExact(tt, "working"); n != 1 {
		t.Errorf("the supervisor's own word is shown %d times, want only the masthead", n)
	}
}

func TestTheHeadWordIsDrawnInItsStateColour(t *testing.T) {
	for _, c := range wordCases() {
		tone := map[string]string{"blocked": "fail", "limited": "wait", "ready": "pass", "working": "accent"}[c.word]
		if tone == "" {
			continue
		}
		for _, dark := range []bool{false, true} {
			k := kit.ColorsFor(dark)
			want := map[string]ui.Color{"fail": k.Fail, "wait": k.Wait, "pass": k.Pass, "accent": k.Accent}[tone]
			tt := sized(t, newApp(t, c.fixture(t)), windowWidth, windowHeight, dark)
			head := bandRect(t, tt, "Supervisor")
			if c.name == "working" || c.name == "decision open" {
				r := bandRect(t, tt, "working")
				head = image.Rect(r.Min.X-28, r.Min.Y-8, r.Max.X+8, r.Max.Y+8)
			}
			if n := countNear(tt.Image(), head, want, 12); n < 20 {
				t.Errorf("%s dark=%v: %d pixels of the %s colour in the pane head, want the word in it", c.name, dark, n, tone)
			}
		}
	}
}

func TestEveryStateWordHasATone(t *testing.T) {
	for word, want := range map[string]string{
		"blocked": "fail", "held": "fail", "unreachable": "fail", "exited": "fail", "interrupted": "fail",
		"limited": "wait", "working": "accent", "ready": "pass",
		"stopped": "neutral", "starting": "neutral", "no supervisor": "neutral", "": "neutral",
	} {
		if got := desktop.ToneOf(word); got != want {
			t.Errorf("tone of %q = %q, want %q", word, got, want)
		}
	}
}

func TestTheWorkingListNamesEachRunningAttemptByItsState(t *testing.T) {
	inBothThemes(t, "working", func(t *testing.T, dark bool) {
		f := goldenFixture(t)
		row := func(ref, attempt, status, agent string) desktop.TaskRow {
			return desktop.TaskRow{Ref: ref, Title: "Job " + ref, Agent: agent,
				Attempt: &desktop.Attempt{Ref: attempt, Task: ref, Harness: "claude", Status: status}}
		}
		f.tasks[fleetID] = desktop.Tasks{Groups: []desktop.TaskGroup{
			{Name: "Active", Tasks: []desktop.TaskRow{
				row("t1", "a1", "running", "working"),
				row("t2", "a2", "running", "quiet"),
				row("t3", "a3", "running", "limited"),
				row("t4", "a4", "running", "blocked"),
				row("t5", "a5", "launching", ""),
				row("t6", "a6", "done", ""),
			}},
			{Name: "Waiting", Tasks: []desktop.TaskRow{row("t1", "a1", "running", "working")}},
		}}
		tt := sized(t, newApp(t, f), windowWidth, windowHeight, dark)
		mustText(t, tt, "Working 5")
		for _, label := range []string{
			"Working a1 on t1: Job t1", "Quiet a2 on t2: Job t2", "Limited a3 on t3: Job t3",
			"Blocked a4 on t4: Job t4", "Starting a5 on t5: Job t5",
		} {
			if n := countExact(tt, label); n != 1 {
				t.Errorf("%q is shown %d times, want once", label, n)
			}
		}
		mustNotText(t, tt, "Job t6")
	})
}
