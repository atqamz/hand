package desktop_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
)

const tasksFailed = "the tasks read failed"

func TestScenesTasksOnlyFailureDrawsTheErrorCard(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		dark          bool
	}{{"wide-light", 1100, 760, false}, {"wide-dark", 1100, 760, true}, {"narrow-light", 880, 760, false}, {"narrow-dark", 880, 760, true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := goldenFixture(t)
			app := newApp(t, f)
			tt := sized(t, app, tc.width, tc.height, tc.dark)
			if tc.width < 1000 {
				clickWorkingTab(t, tt)
			}
			tt.Frame()
			mustNotText(t, tt, "The board could not be read")
			f.tasksErr = errors.New(tasksFailed)
			app.Retry()
			tt.Frame()
			mustText(t, tt, "The board could not be read", tasksFailed, "Retry")
			if n := countText(t, tt, "The board could not be read"); n != 1 {
				t.Fatalf("%d error cards, want 1", n)
			}
			if tc.width >= 1000 {
				mustText(t, tt, "Waiting on you", "Keep the old cookie name?", "Message")
				mustNotText(t, tt, "No tasks")
			}
			if tc.width == windowWidth {
				shot(t, tt, "tasks-error-"+tc.name)
			}
			if tc.width < 1000 {
				click(t, tt, "Needs")
				tt.Frame()
				mustText(t, tt, "The board could not be read", tasksFailed, "Retry", "Waiting on you")
				click(t, tt, "Chat")
				tt.Frame()
				mustNotText(t, tt, "The board could not be read")
				mustNotText(t, tt, tasksFailed)
				mustNotText(t, tt, "Retry")
				clickWorkingTab(t, tt)
				tt.Frame()
			}
			f.tasksErr = nil
			click(t, tt, "Retry")
			tt.Frame()
			mustNotText(t, tt, "The board could not be read")
			mustNotText(t, tt, tasksFailed)
		})
	}
}

type screenFailPoll struct {
	desktop.ReadModel
	err error
}

func (p *screenFailPoll) Poll(ctx context.Context, id string, s desktop.Screen, ref string, c desktop.PollCursors) (desktop.Poll, error) {
	if p.err == nil {
		return p.ReadModel.Poll(ctx, id, s, ref, c)
	}
	return desktop.Poll{StatusFresh: true, StatusRead: true, ScreenErr: p.err, TimelineRead: true}, nil
}

func TestATasksOnlyPollFailureDrawsTheCardAndRecovers(t *testing.T) {
	f := goldenFixture(t)
	model := &screenFailPoll{ReadModel: f}
	app := newDesktop(func() (desktop.ReadModel, error) { return model, nil })
	draftDir(t, app)
	app.Boot()
	clock := newFakeClock()
	app.Clock = clock
	tt := sized(t, app, 1100, 760, false)
	model.err = errors.New(tasksFailed)
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	mustText(t, tt, "Stale · retrying", "The board could not be read", tasksFailed, "Retry", "Waiting on you")
	model.err = nil
	click(t, tt, "Retry")
	tt.Frame()
	mustNotText(t, tt, "The board could not be read")
	mustText(t, tt, "Waiting on you")
}

func TestAFailedTasksReadSaysSoOnEveryPage(t *testing.T) {
	for _, page := range []string{"Chat", "Tasks", "Skills", "Alerts"} {
		for _, path := range []string{"reload", "poll"} {
			inBothThemes(t, page+" by "+path, func(t *testing.T, dark bool) {
				f := goldenFixture(t)
				app := newApp(t, f)
				clock := newFakeClock()
				app.Clock = clock
				tt := sized(t, app, 1100, 760, dark)
				click(t, tt, page)
				read := func() {
					if path == "reload" {
						app.Reload()
					} else {
						app.StartRefresh()
						clock.Advance(desktop.FocusedRefresh)
					}
					tt.Frame()
					tt.Frame()
				}
				f.tasksErr = errors.New(tasksFailed)
				read()
				mustText(t, tt, "Stale · retrying", tasksFailed)
				other := "Skills"
				if page == other {
					other = "Chat"
				}
				click(t, tt, other)
				tt.Frame()
				mustText(t, tt, tasksFailed)
				f.tasksErr = nil
				clock.Advance(time.Hour)
				read()
				mustNotText(t, tt, tasksFailed)
				mustNotText(t, tt, "Stale · retrying")
			})
		}
	}
}

func TestAStatusFailureStillDrawsOneBoardCard(t *testing.T) {
	f := goldenFixture(t)
	f.fail = &desktop.APIError{Status: 503, Code: "unavailable", Message: "the board is restarting"}
	app := newApp(t, f)
	tt := sized(t, app, 1100, 760, false)
	tt.Frame()
	mustText(t, tt, "The board could not be read", "the board is restarting")
	if n := countText(t, tt, "The board could not be read"); n != 1 {
		t.Fatalf("%d error cards, want 1", n)
	}
}
