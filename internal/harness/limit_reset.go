package harness

import (
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/atqamz/hand/internal/lazy"
)

const resetMark = " (~"

var (
	resetStamp      = lazy.MustCompile(`\(~([0-9T:.+-]+Z)\)$`)
	resetClock      = lazy.MustCompile(`(?i)(?:resets|try again at)\s+(?:(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?(?:,|\s+at)?\s+)?(\d{1,2})(?::(\d{2}))?\s*([ap])\.?m\b(?:\s*\(([A-Za-z0-9_+/-]+)\))?`)
	resetAfter      = lazy.MustCompile(`(?i)Resets\s+in\s+(\w+)`)
	resetMonths     = "janfebmaraprmayjunjulaugsepoctnovdec"
	resetYearWindow = 8 * 24 * time.Hour
)

func LimitUntil(name, line string, loc *time.Location, now time.Time) (time.Time, bool) {
	if m := resetStamp.FindStringSubmatch(line); m != nil {
		t, err := time.Parse(time.RFC3339, m[1])
		return t.UTC(), err == nil
	}
	switch name {
	case "claude", "codex":
		return clockReset(line, loc, now)
	case "agy":
		if m := resetAfter.FindStringSubmatch(line); m != nil {
			if d, err := time.ParseDuration(m[1]); err == nil {
				return now.Add(d).UTC(), true
			}
		}
	}
	return time.Time{}, false
}

func clockReset(line string, loc *time.Location, now time.Time) (time.Time, bool) {
	m := resetClock.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}, false
	}
	if m[7] != "" {
		l, err := time.LoadLocation(m[7])
		if err != nil {
			return time.Time{}, false
		}
		loc = l
	}
	if loc == nil {
		loc = time.Local
	}
	hour, _ := strconv.Atoi(m[4])
	minute := 0
	if m[5] != "" {
		minute, _ = strconv.Atoi(m[5])
	}
	if hour < 1 || hour > 12 || minute > 59 {
		return time.Time{}, false
	}
	hour %= 12
	if strings.EqualFold(m[6], "p") {
		hour += 12
	}
	local := now.In(loc)
	at := func(year int, month time.Month, day int) []time.Time {
		return wallTimes(loc, year, month, day, hour, minute)
	}
	firstAfter := func(ts []time.Time, after time.Time) (time.Time, bool) {
		for _, t := range ts {
			if t.After(after) {
				return t, true
			}
		}
		return ts[len(ts)-1], false
	}
	if m[1] == "" {
		t, ok := firstAfter(at(local.Year(), local.Month(), local.Day()), now)
		if !ok {
			t, _ = firstAfter(at(local.Year(), local.Month(), local.Day()+1), now)
		}
		return t.UTC(), true
	}
	month := time.Month(strings.Index(resetMonths, strings.ToLower(m[1]))/3 + 1)
	day, _ := strconv.Atoi(m[2])
	validDate := func(year int) bool {
		t := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
		return day >= 1 && t.Year() == year && t.Month() == month && t.Day() == day
	}
	year := local.Year()
	if m[3] != "" {
		year, _ = strconv.Atoi(m[3])
		if !validDate(year) {
			return time.Time{}, false
		}
		t, _ := firstAfter(at(year, month, day), now)
		return t.UTC(), true
	}
	if !validDate(year) {
		return time.Time{}, false
	}
	t, ok := firstAfter(at(year, month, day), now)
	if !ok {
		next, _ := firstAfter(at(year+1, month, day), now)
		if next.Sub(now) > resetYearWindow {
			return time.Time{}, false
		}
		t = next
	}
	return t.UTC(), true
}

func wallTimes(loc *time.Location, year int, month time.Month, day, hour, minute int) []time.Time {
	base := time.Date(year, month, day, hour, minute, 0, 0, time.UTC)
	want := time.Date(year, month, day, 12, 0, 0, 0, time.UTC)
	offsets := map[int]bool{}
	for _, probe := range []time.Time{base.Add(-24 * time.Hour), base, base.Add(24 * time.Hour)} {
		_, off := probe.In(loc).Zone()
		offsets[off] = true
	}
	var out []time.Time
	for off := range offsets {
		t := base.Add(-time.Duration(off) * time.Second).In(loc)
		if t.Hour() == hour && t.Minute() == minute && t.Day() == want.Day() && t.Month() == want.Month() && t.Year() == want.Year() {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		t := time.Date(year, month, day, hour, minute, 0, 0, loc)
		_, before := t.Zone()
		_, after := t.Add(3 * time.Hour).Zone()
		out = append(out, t.Add(time.Duration(after-before)*time.Second))
	}
	slices.SortFunc(out, func(a, b time.Time) int { return a.Compare(b) })
	return out
}
