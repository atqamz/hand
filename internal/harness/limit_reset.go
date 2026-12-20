package harness

import (
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/atqamz/hand/internal/lazy"
)

const resetMark = " (~"

var (
	resetStamp   = lazy.MustCompile(`\(~([0-9T:.+-]+Z)\)$`)
	resetClock   = lazy.MustCompile(`(?i)(?:resets|try again at)\s+(?:(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?(?:,|\s+at)?\s+)?(\d{1,2})(?::(\d{2}))?\s*([ap])\.?m\b(?:\s*\(([A-Za-z0-9_+/-]+)\))?`)
	resetAfter   = lazy.MustCompile(`(?i)Resets\s+in\s+(\w+)`)
	resetMonths  = "janfebmaraprmayjunjulaugsepoctnovdec"
	resetPastCut = 180 * 24 * time.Hour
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
	at := func(year int, month time.Month, day int) time.Time {
		t := time.Date(year, month, day, hour, minute, 0, 0, loc)
		if t.Hour() != hour || t.Minute() != minute {
			_, before := t.Zone()
			_, after := t.Add(3 * time.Hour).Zone()
			t = t.Add(time.Duration(after-before) * time.Second)
		}
		return t
	}
	if m[1] == "" {
		t := at(local.Year(), local.Month(), local.Day())
		if !t.After(now) {
			t = at(local.Year(), local.Month(), local.Day()+1)
		}
		return t.UTC(), true
	}
	month := time.Month(strings.Index(resetMonths, strings.ToLower(m[1]))/3 + 1)
	day, _ := strconv.Atoi(m[2])
	year := local.Year()
	if m[3] != "" {
		year, _ = strconv.Atoi(m[3])
		return at(year, month, day).UTC(), true
	}
	t := at(year, month, day)
	if t.Before(now.Add(-resetPastCut)) {
		t = at(year+1, month, day)
	}
	return t.UTC(), true
}
