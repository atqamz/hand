package budget

import (
	"math"
	"testing"
	"time"
	_ "time/tzdata"
)

func at(loc *time.Location, month time.Month, day, hour, minute int) time.Time {
	return time.Date(2026, month, day, hour, minute, 0, 0, loc)
}

func TestOpenShare(t *testing.T) {
	jerusalem, err := time.LoadLocation("Asia/Jerusalem")
	if err != nil {
		t.Fatal(err)
	}
	reset := at(time.UTC, 9, 30, 14, 0)
	spring := at(jerusalem, 4, 1, 14, 0)
	for _, c := range []struct {
		name       string
		daily      float64
		now, reset time.Time
		open       float64
		until      time.Time
	}{
		{"new week", 20, at(time.UTC, 9, 23, 14, 0), reset, 8, at(time.UTC, 9, 24, 0, 0)},
		{"thursday", 20, at(time.UTC, 9, 24, 12, 0), reset, 28, at(time.UTC, 9, 25, 0, 0)},
		{"friday holds over the weekend", 20, at(time.UTC, 9, 25, 12, 0), reset, 48, at(time.UTC, 9, 28, 0, 0)},
		{"sunday opens nothing", 20, at(time.UTC, 9, 27, 23, 0), reset, 48, at(time.UTC, 9, 28, 0, 0)},
		{"monday", 20, at(time.UTC, 9, 28, 0, 0), reset, 68, at(time.UTC, 9, 29, 0, 0)},
		{"tuesday", 20, at(time.UTC, 9, 29, 9, 0), reset, 88, at(time.UTC, 9, 30, 0, 0)},
		{"reset day", 20, at(time.UTC, 9, 30, 0, 0), reset, 100, reset},
		{"capped", 60, at(time.UTC, 9, 25, 12, 0), reset, 100, reset},
		{"half percent", 20.5, at(time.UTC, 9, 24, 12, 0), reset, 29, at(time.UTC, 9, 25, 0, 0)},
		{"reset a second past the minute", 20, at(time.UTC, 9, 29, 9, 0), reset.Add(time.Second), 88, at(time.UTC, 9, 30, 0, 0)},
		{"reset a second before midnight", 20, at(time.UTC, 9, 29, 9, 0), at(time.UTC, 9, 30, 0, 0).Add(-time.Second), 100, at(time.UTC, 9, 30, 0, 0)},
		{"a short friday opens a whole day", 20, at(jerusalem, 3, 27, 12, 0), spring, 49, at(jerusalem, 3, 30, 0, 0)},
	} {
		open, until := Open(c.daily, c.now, c.reset)
		if math.Floor(open+1e-6) != c.open || !until.Equal(c.until) {
			t.Errorf("%s: %.3f%% until %s, want %v%% until %s", c.name, open, until, c.open, c.until)
		}
	}
}

func TestOpenShareNeverFallsAndEndsWhole(t *testing.T) {
	for _, reset := range []time.Time{
		at(time.UTC, 9, 29, 3, 0), at(time.UTC, 9, 30, 14, 0), at(time.UTC, 9, 30, 23, 30),
		at(time.UTC, 10, 2, 23, 30), at(time.UTC, 9, 28, 0, 0),
	} {
		last := 0.0
		for now := reset.Add(-week); now.Before(reset); now = now.Add(30 * time.Minute) {
			open, until := Open(20, now, reset)
			if open < last || open > 100 || !until.After(now) || until.After(reset) {
				t.Fatalf("reset %s at %s: %.3f%% until %s after %.3f%%", reset, now, open, until, last)
			}
			last = open
		}
		if last < 100-1e-6 {
			t.Errorf("reset %s: the week ends at %.3f%%", reset, last)
		}
	}
}
