package desktop_test

import (
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

const (
	oneWeb     = "https://example.com/p71"
	onePath    = "/srv/p/design.md"
	oneDoc     = "reports/t1/design.md"
	onePicture = "reports/t1/one.png"
	oneText    = "see t71, " + oneWeb + " and " + onePath
)

func oneFixture(t *testing.T) *fixture {
	t.Helper()
	inUTC(t)
	f := withDocs(t, viewFixture(t))
	f.features = []string{"events", "links"}
	f.linkTable = map[string]desktop.Link{onePath: link(oneDoc)}
	f.docBytes[onePicture] = stripes(t, 480, 270, color.RGBA{0x40, 0x7a, 0xcc, 255})
	f.docs[onePicture] = desktop.Doc{Path: onePicture, Name: "one.png", Kind: "image", Size: 100, At: at("1")}
	return f
}

type onePlace struct {
	name     string
	pictures bool
	open     func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester)
}

func oneOpen(t *testing.T, f *fixture, ref string) (*desktop.App, *ui.Tester) {
	t.Helper()
	app := newApp(t, f)
	tt := sized(t, app, 1100, 2400, false)
	if ref != "" {
		app.OpenRef(ref)
	}
	return app, tt
}

func oneAttempt(set func(*desktop.AttemptDetail, string)) func(*testing.T, *fixture, string) (*desktop.App, *ui.Tester) {
	return func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		ad := f.attempt[fleetID]
		ad.Brief, ad.Events, ad.Reports, ad.Transcript = "", nil, nil, desktop.Transcript{}
		set(&ad, text)
		f.attempt[fleetID] = ad
		return oneOpen(t, f, ad.Attempt.Ref)
	}
}

func oneTask(set func(*desktop.TaskDetail, string)) func(*testing.T, *fixture, string) (*desktop.App, *ui.Tester) {
	return func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		td := f.task[fleetID]
		td.Task.Goal, td.Events, td.Reports, td.Decisions, td.Delivered = "", nil, nil, nil, nil
		set(&td, text)
		f.task[fleetID] = td
		return oneOpen(t, f, "t1")
	}
}

var onePlaces = []onePlace{
	{"task goal", true, oneTask(func(td *desktop.TaskDetail, text string) { td.Task.Goal = text })},
	{"brief", true, oneAttempt(func(ad *desktop.AttemptDetail, text string) { ad.Brief = text })},
	{"task timeline", false, oneTask(func(td *desktop.TaskDetail, text string) {
		td.Events = []desktop.Event{{At: "2026-11-01T04:45:00Z", Kind: "task.created", Detail: text}}
	})},
	{"attempt timeline", false, oneAttempt(func(ad *desktop.AttemptDetail, text string) {
		ad.Events = []desktop.Event{{At: "2026-11-01T04:45:00Z", Kind: "attempt.started", Detail: text}}
	})},
	{"attempt message", true, oneAttempt(func(ad *desktop.AttemptDetail, text string) {
		ad.Transcript = desktop.Transcript{Shown: true, Turns: []desktop.Turn{{Role: "assistant", At: "2026-11-01T04:45:00Z", Text: text}}}
	})},
	{"attempt reason", false, oneAttempt(func(ad *desktop.AttemptDetail, text string) { ad.Attempt.Reason = text })},
	{"failure reason", false, func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		st := f.status[fleetID]
		st.Needs = desktop.Needs{Waiting: 1, WorstCount: 1, Items: []desktop.Need{{Kind: "failure", Title: "Export failed", Word: "failed", Tone: "fail", Attempt: "a4", Reason: text, CreatedAt: "2026-11-01T04:45:00Z"}}}
		f.status[fleetID] = st
		return oneOpen(t, f, "")
	}},
	{"option note", false, func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		dd := f.decision[fleetID]
		dd.Options = []desktop.Option{{Key: "1", Value: "keep", Label: "Keep it", Note: text}, {Key: "2", Value: "drop", Label: "Drop it"}}
		f.decision[fleetID] = dd
		return oneOpen(t, f, dd.Decision.Ref)
	}},
	{"option note of an answered decision", false, func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		dd := f.decision[fleetID]
		dd.Decision.Status, dd.Decision.Answer, dd.Decision.AnsweredBy = "answered", "1. Keep", "operator"
		dd.Decision.ClosedAt = "2026-11-01T04:45:00Z"
		dd.Options = []desktop.Option{{Key: "1", Value: "1. Keep", Label: "Keep it", Note: text}, {Key: "2", Value: "2. Drop", Label: "Drop it"}}
		f.decision[fleetID] = dd
		return oneOpen(t, f, dd.Decision.Ref)
	}},
	{"answered note", true, func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		dd := f.decision[fleetID]
		dd.Decision.Status, dd.Decision.Answer, dd.Decision.AnsweredBy = "answered", text, "operator"
		dd.Decision.ClosedAt = "2026-11-01T04:45:00Z"
		dd.Options = nil
		f.decision[fleetID] = dd
		return oneOpen(t, f, dd.Decision.Ref)
	}},
	{"answer on the task page", false, oneTask(func(td *desktop.TaskDetail, text string) {
		td.Decisions = []desktop.Decision{{Ref: "d0", Task: "t1", Status: "answered", Headline: "Rename?", Answer: text}}
	})},
	{"own message", true, func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		tl := f.timeline[fleetID]
		tl.Entries = []desktop.Entry{operator(text)}
		f.timeline[fleetID] = tl
		st := f.status[fleetID]
		st.Needs = desktop.Needs{}
		f.status[fleetID] = st
		return oneOpen(t, f, "")
	}},
	{"report on a card", true, oneCard(func(f *fixture, text string) desktop.Need {
		return desktop.Need{Kind: "report", Ref: "r1", Task: "t1", Report: "r1", Attempt: "a1", Status: "done", Excerpt: text}
	})},
	{"question on a card", true, oneCard(func(f *fixture, text string) desktop.Need {
		dd := f.decision[fleetID]
		dd.Decision.Question = text
		f.decision[fleetID] = dd
		return desktop.Need{Kind: "decision", Ref: dd.Decision.Ref, Task: "t1", Decision: dd.Decision.Ref}
	})},
	{"supervisor reply", true, func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		tl := f.timeline[fleetID]
		tl.Entries = []desktop.Entry{supervisor(text)}
		f.timeline[fleetID] = tl
		st := f.status[fleetID]
		st.Needs = desktop.Needs{}
		f.status[fleetID] = st
		return oneOpen(t, f, "")
	}},
	{"opened supervisor entry", true, oneEntry("supervisor")},
	{"opened own entry", true, oneEntry("operator")},
	{"opened decision entry", true, oneEntry("decision")},
	{"opened task entry", true, oneEntry("task")},
	{"alert text", false, func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		f = withAlerts(f)
		f.alerts.Alerts = []desktop.AlertReceipt{{Seq: 1, At: "2026-11-24T10:05:00Z", Kind: "worker.idle", Text: text, FetchedAt: "2026-11-24T10:05:02Z"}}
		app, tt := oneOpen(t, f, "")
		app.Show(desktop.AlertsScreen)
		return app, tt
	}},
	{"plain-text file", false, func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		f.docLines["reports/t1/notes.txt"] = []string{"first", "    " + text}
		app, tt := oneOpen(t, f, "")
		app.OpenDoc("reports/t1/notes.txt")
		return app, tt
	}},
	{"table cell", false, func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		body := "note,state\n\"" + text + "\",done\n"
		f.docBytes["reports/t1/x.csv"] = []byte(body)
		f.docs["reports/t1/x.csv"] = desktop.Doc{Path: "reports/t1/x.csv", Name: "x.csv", Kind: "csv", Text: true, Size: int64(len(body)), At: at("1")}
		f.docLines["reports/t1/x.csv"] = strings.Split(strings.TrimSuffix(body, "\n"), "\n")
		app, tt := oneOpen(t, f, "")
		app.OpenDoc("reports/t1/x.csv")
		return app, tt
	}},
	{"secret card on the rail", true, oneSecretCard(false)},
	{"secret card page", true, oneSecretCard(true)},
}

func oneSecretCard(page bool) func(*testing.T, *fixture, string) (*desktop.App, *ui.Tester) {
	return func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		dd := f.decision[fleetID]
		dd.Decision.Headline, dd.Decision.Question, dd.Body = "Needs a secret", "Needs a secret\n\n"+text, text
		dd.Options, dd.Secret = nil, &desktop.SecretAsk{Name: "deploy-key"}
		f.decision[fleetID] = dd
		st := f.status[fleetID]
		st.Needs = desktop.Needs{Waiting: 1, Items: []desktop.Need{decisionNeed(dd.Decision.Ref)}}
		f.status[fleetID] = st
		if page {
			return oneOpen(t, f, dd.Decision.Ref)
		}
		return oneOpen(t, f, "")
	}
}

func oneCard(set func(*fixture, string) desktop.Need) func(*testing.T, *fixture, string) (*desktop.App, *ui.Tester) {
	return func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		need := set(f, text)
		need.Title, need.Word, need.Tone, need.CreatedAt = "Export", "waiting", "neutral", "2026-11-01T04:45:00Z"
		st := f.status[fleetID]
		st.Needs = desktop.Needs{Waiting: 1, WorstCount: 1, Items: []desktop.Need{need}}
		f.status[fleetID] = st
		return oneOpen(t, f, "")
	}
}

func oneEntry(who string) func(*testing.T, *fixture, string) (*desktop.App, *ui.Tester) {
	return func(t *testing.T, f *fixture, text string) (*desktop.App, *ui.Tester) {
		m := newHistModel(f)
		m.features = []string{"fleets", "history", "links"}
		m.entries["y2"] = desktop.HistoryEntry{Ref: "y2", Who: who, At: "2026-11-24T09:01:00Z", Text: text}
		app := historyApp(t, m)
		tt := sized(t, app, 1100, 2400, false)
		app.OpenHistoryHit(desktop.HistoryHit{Ref: "y2", Who: who})
		return app, tt
	}
}

func settleOne(tt *ui.Tester) {
	for range 8 {
		tt.Frame()
	}
}

func (p onePlace) in(t *testing.T, dark bool, text string) (*desktop.App, *ui.Tester) {
	t.Helper()
	app, tt := p.open(t, oneFixture(t), text)
	tt.SetDark(dark)
	settleOne(tt)
	return app, tt
}

func TestEveryTextLinksRefsPathsAndWebAddresses(t *testing.T) {
	for _, place := range onePlaces {
		t.Run(place.name, func(t *testing.T) {
			both(t, func(t *testing.T, dark bool) {
				for _, target := range []string{"t71", oneWeb, onePath} {
					app, tt := place.in(t, dark, oneText)
					if _, ok := tt.Find(target); !ok {
						t.Errorf("%q is not a link: %q", target, tt.Texts())
						continue
					}
					click(t, tt, target)
					settleOne(tt)
					switch target {
					case "t71":
						if app.Screen != desktop.TaskScreen || app.Ref != "t71" {
							t.Errorf("t71 opened screen %v %q", app.Screen, app.Ref)
						}
					case oneWeb:
						if got := tt.OpenedURLs(); len(got) != 1 || got[0] != oneWeb {
							t.Errorf("the web address opened %q", got)
						}
					case onePath:
						if app.Screen != desktop.DocScreen || desktop.DocShown(app) != oneDoc {
							t.Errorf("the path opened screen %v %q", app.Screen, desktop.DocShown(app))
						}
					}
					if app.AnswerChoice != "" || len(app.AnswerChoices) != 0 {
						t.Errorf("the link to %q also picked %q %q", target, app.AnswerChoice, app.AnswerChoices)
					}
				}
			})
		})
	}
}

func TestEveryWrittenTextDrawsItsPictures(t *testing.T) {
	for _, place := range onePlaces {
		if !place.pictures {
			continue
		}
		t.Run(place.name, func(t *testing.T) {
			both(t, func(t *testing.T, dark bool) {
				_, tt := place.in(t, dark, "before\n![The cart]("+onePicture+")\nafter")
				if _, ok := tt.Find("Picture The cart"); !ok {
					t.Errorf("no picture: %q", tt.Texts())
				}
			})
		})
	}
}

func TestNoTextDrawsADirectionCharacter(t *testing.T) {
	for _, place := range onePlaces {
		for name, text := range map[string]string{
			"with a link":    "Log in at \u202e" + oneWeb + "\u202c to retry",
			"without a link": "Log in \u202enow\u202c to retry",
		} {
			t.Run(place.name+" "+name, func(t *testing.T) {
				both(t, func(t *testing.T, dark bool) {
					_, tt := place.in(t, dark, text)
					all := strings.Join(tt.Texts(), "\n")
					if strings.ContainsAny(all, "\u202e\u202c") || !strings.Contains(all, "U+202E") {
						t.Errorf("drew %q", tt.Texts())
					}
				})
			})
		}
	}
}

func TestJoinedEmojiAndRightToLeftLettersStayAsWritten(t *testing.T) {
	const text = "\U0001F469\u200d\U0001F4BB \u05e9\u05dc\u05d5\u05dd \u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645"
	for _, place := range onePlaces {
		t.Run(place.name, func(t *testing.T) {
			both(t, func(t *testing.T, dark bool) {
				_, tt := place.in(t, dark, text)
				if all := strings.Join(tt.Texts(), "\n"); !strings.Contains(all, text) {
					t.Errorf("drew %q", tt.Texts())
				}
			})
		})
	}
}

func TestYourMessageShowsAsTyped(t *testing.T) {
	seven := strings.Repeat("![a]("+onePicture+")\n", 6) + "![7](reports/t1/two.png)"
	for _, name := range []string{"own message", "opened own entry", "opened decision entry", "opened task entry", "answered note"} {
		i := slices.IndexFunc(onePlaces, func(p onePlace) bool { return p.name == name })
		for _, row := range []struct{ typed, shown string }{
			{"keep **this** and `that`", "keep **this** and `that`"},
			{"![x](https://example.com/y.png)", "![x](https://example.com/y.png)"},
			{"![shot](/tmp/y.png)", "![shot](/tmp/y.png)"},
			{seven, "![7](reports/t1/two.png)"},
			{"\n\n  two blanks\n\n\nnext\n\n", "\n\n  two blanks\n\n\nnext\n\n"},
			{"\n\n  see " + oneWeb + "\n\n", "\n\n  see "},
			{"![a](" + onePicture + ")\n\nafter the blank", "\nafter the blank"},
		} {
			if name == "answered note" && strings.HasPrefix(row.typed, "\n") {
				continue
			}
			t.Run(name+" "+row.typed, func(t *testing.T) {
				both(t, func(t *testing.T, dark bool) {
					_, tt := onePlaces[i].in(t, dark, row.typed)
					if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.HasPrefix(s, row.shown) }) {
						t.Errorf("drew %q, want %q", tt.Texts(), row.shown)
					}
				})
			})
		}
	}
}

func TestTheKeyboardOpensALinkInATableCell(t *testing.T) {
	i := slices.IndexFunc(onePlaces, func(p onePlace) bool { return p.name == "table cell" })
	for name, key := range map[string]ui.Key{"Enter": ui.KeyEnter, "Space": ui.KeySpace} {
		t.Run(name, func(t *testing.T) {
			both(t, func(t *testing.T, dark bool) {
				for tabs := 1; tabs <= 8; tabs++ {
					_, tt := onePlaces[i].in(t, dark, oneText)
					for range tabs {
						tt.Key(0, ui.KeyTab)
						settleOne(tt)
					}
					tt.Key(0, key)
					settleOne(tt)
					if got := tt.OpenedURLs(); len(got) == 1 && got[0] == oneWeb {
						return
					}
				}
				t.Errorf("no Tab stop whose %s opens the link", name)
			})
		})
	}
}

func TestTheBriefCanBeSelectedAndCopied(t *testing.T) {
	const brief = "alpha beta gamma"
	i := slices.IndexFunc(onePlaces, func(p onePlace) bool { return p.name == "brief" })
	both(t, func(t *testing.T, dark bool) {
		_, tt := onePlaces[i].in(t, dark, brief)
		r, ok := tt.Find(brief)
		if !ok {
			t.Fatalf("no brief: %q", tt.Texts())
		}
		tt.Press(r.X+1, r.Y+2)
		tt.Move(r.X+r.W-1, r.Y+r.H-2)
		tt.Release(r.X+r.W-1, r.Y+r.H-2)
		tt.Key(ui.Cmd, ui.KeyC)
		if got := tt.Clipboard(); got != brief {
			t.Errorf("clipboard = %q, want %q", got, brief)
		}
	})
}

func TestASkillSourceAddressIsALink(t *testing.T) {
	const source = "https://github.com/example/notes.git"
	both(t, func(t *testing.T, dark bool) {
		f := scopes(goldenFixture(t), "fleet/")
		f.skills.Scopes[0].Skills = append(f.skills.Scopes[0].Skills, desktop.Skill{Name: "notes", Source: source, Ref: "v1", State: "current"})
		_, tt := skillsApp(t, f)
		tt.SetDark(dark)
		tt.SetSize(windowWidth, 1400)
		if _, ok := tt.Find(source); !ok {
			t.Fatalf("the source is not a link: %q", tt.Texts())
		}
		click(t, tt, source)
		if got := tt.OpenedURLs(); len(got) != 1 || got[0] != source {
			t.Errorf("the source opened %q", got)
		}
	})
}

func TestTheBriefHasACopyButton(t *testing.T) {
	const brief = "alpha **beta** gamma"
	i := slices.IndexFunc(onePlaces, func(p onePlace) bool { return p.name == "brief" })
	inBothThemes(t, "brief", func(t *testing.T, dark bool) {
		_, tt := onePlaces[i].open(t, oneFixture(t), brief)
		tt.SetDark(dark)
		settleOne(tt)
		click(t, tt, "Copy the brief")
		tt.Frame()
		if got := tt.Clipboard(); got != brief {
			t.Errorf("clipboard = %q, want %q", got, brief)
		}
		mustText(t, tt, "Copied")
	})
}
