package budget

import "time"

const week = 7 * 24 * time.Hour

func Open(daily float64, now, reset time.Time) (open float64, until time.Time) {
	loc := now.Location()
	reset = reset.Round(time.Minute)
	start := reset.Add(-week).In(loc)
	if now.Before(start) {
		now = start
	}
	y, m, d := start.Date()
	for i := 0; ; i++ {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, loc)
		if !day.Before(reset) {
			break
		}
		next := time.Date(y, m, d+i+1, 0, 0, 0, 0, loc)
		if w := day.Add(12 * time.Hour).Weekday(); w == time.Saturday || w == time.Sunday {
			continue
		}
		from, to := day, next
		if start.After(from) {
			from = start
		}
		if reset.Before(to) {
			to = reset
		}
		if !to.After(from) {
			continue
		}
		if from.After(now) {
			until = from
			break
		}
		open += daily * float64(to.Sub(from)) / float64(next.Sub(day))
	}
	if until.IsZero() || open >= 100-1e-6 {
		until = reset
	}
	return min(open, 100), until.In(loc)
}

func reached(used, open float64) bool { return used >= open*(1-1e-9) }

func nextOpen(daily, used float64, now, reset time.Time) (at time.Time, open float64) {
	for at = now; ; {
		open, until := Open(daily, at, reset)
		if !reached(used, open) {
			return at, open
		}
		if !until.Before(reset.Round(time.Minute)) {
			reset, used = reset.Add(week), 0
		}
		at = until
	}
}
