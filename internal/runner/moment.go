package runner

import "time"

type Moment struct{ Steady, Wall time.Duration }

var begun = time.Now()

func Now() Moment {
	now := time.Now()
	return Moment{Steady: now.Sub(begun), Wall: time.Duration(now.UnixNano())}
}

func (m Moment) Longest(since Moment) time.Duration {
	return max(m.Steady-since.Steady, m.Wall-since.Wall, 0)
}

func (m Moment) Shortest(since Moment) time.Duration {
	return max(min(m.Steady-since.Steady, m.Wall-since.Wall), 0)
}
