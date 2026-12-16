package state

import (
	"context"
	"math/rand"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

const unwatchedClockTick = time.Millisecond

func unwatchedClockStore(t *testing.T) *Store {
	t.Helper()
	var reads atomic.Int64
	s, err := Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time {
		return fixed.Add(time.Duration(reads.Add(1)-1) * unwatchedClockTick)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	seedProject(t, s)
	return s
}

func checkUnwatchedReadsTheClockOnce(t *testing.T, s *Store, rng *rand.Rand) {
	t.Helper()
	ctx := context.Background()
	add := func(status string) {
		t.Helper()
		task, err := s.AddTask(ctx, "hand", "Task", "")
		if err != nil {
			t.Fatal(err)
		}
		if status != StatusInbox {
			if _, err := s.Transition(ctx, task.ID, status); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 1 + rng.Intn(4) {
		add(StatusActive)
	}
	for range rng.Intn(3) {
		add(StatusInbox)
	}
	timers := 1 + rng.Intn(5)
	var added []int64
	for i := range timers {
		frac := time.Duration(rng.Int63n(int64(unwatchedClockTick))) + 1
		after := timerWatchHorizon + time.Duration(2*(timers-i))*unwatchedClockTick + frac
		timer, err := s.AddTimer(ctx, TimerSpec{After: after})
		if err != nil {
			t.Fatal(err)
		}
		added = append(added, timer.ID)
	}
	t.Cleanup(func() {
		for _, id := range added {
			if _, err := s.CancelTimer(context.Background(), id); err != nil {
				t.Errorf("cancel timer %d: %v", id, err)
			}
		}
	})
	u, err := s.Unwatched(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if u.Far.ID == 0 {
		t.Fatalf("no far timer in %+v", u)
	}
	if u.Idle != u.At.Sub(u.Since) {
		t.Fatalf("idle %v, but at - since = %v", u.Idle, u.At.Sub(u.Since))
	}
	if u.FarIn != u.Far.Due.Sub(u.At) {
		t.Fatalf("far in %v, but due - at = %v", u.FarIn, u.Far.Due.Sub(u.At))
	}
	if want := u.Far.Due.After(u.At.Add(timerWatchHorizon)); u.Far.Beyond != want {
		t.Fatalf("far beyond = %v, but due after at + horizon = %v", u.Far.Beyond, want)
	}
}

func TestUnwatchedOneClockReadProperty(t *testing.T) {
	s := unwatchedClockStore(t)
	rng := rand.New(rand.NewSource(1))
	for i := range 200 {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			checkUnwatchedReadsTheClockOnce(t, s, rng)
		})
	}
}

func FuzzUnwatchedReadsTheClockOnce(f *testing.F) {
	for _, seed := range []int64{1, 2, 3, 42, 2026} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed int64) {
		s := unwatchedClockStore(t)
		checkUnwatchedReadsTheClockOnce(t, s, rand.New(rand.NewSource(seed)))
	})
}
