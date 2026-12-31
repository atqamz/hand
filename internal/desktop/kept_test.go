package desktop_test

import (
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
)

const (
	keptReason = "it has uncommitted changes"
	keptDigest = "0123456789abcdef0123456789abcdef"
)

func keptFixture(t *testing.T, dirty *desktop.Dirty) *fixture {
	t.Helper()
	f := goldenFixture(t)
	st := f.status[fleetID]
	st.Needs.Items = []desktop.Need{{
		Kind: "kept", Ref: "a2", Title: "Worktree kept: " + keptReason, Word: "KEPT", Tone: "neutral",
		Task: "t2", Attempt: "a2", CreatedAt: "2026-11-01T04:40:00Z",
	}}
	st.Needs.Waiting = 1
	f.status[fleetID] = st
	d := f.attemptRefs["a2"]
	d.Attempt.Kept = keptReason
	d.Dirty = dirty
	f.attemptRefs["a2"] = d
	return f
}

func dirtyThree() *desktop.Dirty {
	return &desktop.Dirty{
		Paths:  []string{" M internal/session/cookie.go", " M internal/session/cookie_test.go", "?? notes/wip.txt"},
		Total:  3,
		Digest: keptDigest,
	}
}

func TestScenesNeedsKept(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(mode, func(t *testing.T) {
			tt := darkTester(newApp(t, keptFixture(t, dirtyThree())), dark)
			mustText(t, tt, keptReason, " M internal/session/cookie.go", "?? notes/wip.txt",
				"Clean worktree", "Discard changes and clean", "Ask the supervisor")
			shot(t, tt, "needs-kept-open-"+mode)
		})
		t.Run("confirm-"+mode, func(t *testing.T) {
			tt := darkTester(newApp(t, keptFixture(t, dirtyThree())), dark)
			click(t, tt, "Discard changes and clean")
			tt.Frame()
			mustText(t, tt, "Discard 3 files in a2 and remove the worktree? The branch is kept.", "Discard 3 files", "Keep them")
			shot(t, tt, "needs-kept-confirm-"+mode)
		})
	}
}

func TestDiscardingAKeptWorktreeRemovesItsTicketOnTheNextRead(t *testing.T) {
	f := keptFixture(t, dirtyThree())
	app := newApp(t, f)
	tt := darkTester(app, false)
	click(t, tt, "Discard changes and clean")
	tt.Frame()
	if f.count("clean:a2") != 0 {
		t.Fatal("the first click cleaned before the confirmation")
	}
	click(t, tt, "Discard 3 files")
	tt.Frame()
	tt.Frame()
	f.mu.Lock()
	ref, discard, digest := f.cleanRef, f.cleanDiscard, f.cleanDigest
	f.mu.Unlock()
	if ref != "a2" || !discard || digest != keptDigest {
		t.Fatalf("clean %q discard=%v digest=%q", ref, discard, digest)
	}
	tt.Advance(time.Second)
	tt.Frame()
	mustNotText(t, tt, "Discard changes and clean")
	mustNotText(t, tt, keptReason)
	mustText(t, tt, "Cleaned a2")
}

func TestKeepingTheChangesDisarmsTheConfirmation(t *testing.T) {
	f := keptFixture(t, dirtyThree())
	tt := darkTester(newApp(t, f), false)
	click(t, tt, "Discard changes and clean")
	tt.Frame()
	click(t, tt, "Keep them")
	tt.Frame()
	mustNotText(t, tt, "Discard 3 files")
	if f.count("clean:a2") != 0 {
		t.Fatal("cleaned after Keep them")
	}
}

func TestTheConfirmationComesBackRightAfterKeepThem(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		f := keptFixture(t, dirtyThree())
		app, clock := newApp(t, f), newFakeClock()
		app.Now = clock.Now
		h := &heldWindow{t: t, f: f, app: app, tt: sized(t, app, width, height, dark), clock: clock}
		h.wait()
		h.scrollArea("Open ticket", 9000)
		h.click("Discard changes and clean")
		h.wait()
		h.scrollArea("Open ticket", 9000)
		h.click("Keep them")
		h.tt.Frame()
		h.click("Discard changes and clean")
		h.tt.Frame()
		mustText(t, h.tt, "Discard 3 files")
	})
}

func TestACleanWorktreeCleansWithoutDiscard(t *testing.T) {
	f := keptFixture(t, &desktop.Dirty{Total: 0, Digest: keptDigest})
	tt := darkTester(newApp(t, f), false)
	_ = tt.Click("Discard changes and clean")
	tt.Frame()
	mustNotText(t, tt, "Discard 0 files")
	click(t, tt, "Clean worktree")
	tt.Frame()
	f.mu.Lock()
	ref, discard, digest := f.cleanRef, f.cleanDiscard, f.cleanDigest
	f.mu.Unlock()
	if ref != "a2" || discard || digest != keptDigest {
		t.Fatalf("clean %q discard=%v digest=%q", ref, discard, digest)
	}
}

func TestADirtyWorktreeDoesNotCleanWithoutDiscard(t *testing.T) {
	f := keptFixture(t, dirtyThree())
	tt := darkTester(newApp(t, f), false)
	_ = tt.Click("Clean worktree")
	tt.Frame()
	if f.count("clean:a2") != 0 {
		t.Fatal("a dirty worktree was cleaned without a discard")
	}
}

func TestAStaleDirtyListIsReadAgain(t *testing.T) {
	f := keptFixture(t, dirtyThree())
	f.cleanErr = &desktop.APIError{Status: 409, Code: "conflict", Message: "the changes in the worktree differ from the list you saw; nothing was removed"}
	app := newApp(t, f)
	tt := darkTester(app, false)
	reads := f.count("attempt:a2")
	click(t, tt, "Discard changes and clean")
	tt.Frame()
	click(t, tt, "Discard 3 files")
	tt.Frame()
	mustText(t, tt, "the changes in the worktree differ from the list you saw; nothing was removed", "Discard changes and clean")
	if f.count("attempt:a2") <= reads {
		t.Fatalf("the attempt was not read again: %d reads, had %d", f.count("attempt:a2"), reads)
	}
}

func TestAskingTheSupervisorToSettleFillsTheComposer(t *testing.T) {
	f := keptFixture(t, dirtyThree())
	app := newApp(t, f)
	tt := darkTester(app, false)
	click(t, tt, "Ask the supervisor")
	tt.Frame()
	if app.Draft != "Settle a2: "+keptReason {
		t.Fatalf("draft %q", app.Draft)
	}
	if f.count("clean:a2") != 0 {
		t.Fatal("asking the supervisor cleaned the worktree")
	}
}

func TestAStaleKeptTicketIgnoresTheCleanedAttemptsKeptReason(t *testing.T) {
	f := keptFixture(t, dirtyThree())
	d := f.attemptRefs["a2"]
	d.Attempt.CleanedAt = "2026-11-01T05:00:00Z"
	d.Attempt.Kept = "a newer reason"
	f.attemptRefs["a2"] = d
	tt := darkTester(newApp(t, f), false)
	mustText(t, tt, keptReason, "Clean worktree")
	mustNotText(t, tt, "a newer reason")
}
