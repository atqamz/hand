package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/lazy"
)

const UnknownHold = time.Hour

const everyModel = "*"

const continuesNote = " (continues by itself)"

var (
	accountLimit = lazy.MustCompile(`^You['’]ve hit your (?:(?:session|weekly|usage) )?limit(?:$|\.| ·| \(~)`)
	modelLimit   = lazy.MustCompile(`^You've hit your (Opus|Sonnet|Haiku|Fable) (?:(?:session|weekly|usage) )?limit`)
)

func LimitModel(line string) string {
	if m := modelLimit.FindStringSubmatch(line); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

func limitScope(line string) string {
	if accountLimit.MatchString(line) {
		return everyModel
	}
	return LimitModel(line)
}

func keptLine(old, line string) string {
	was, now := limitScope(old), limitScope(line)
	switch {
	case was == everyModel || was == now:
		return line
	case now == everyModel:
		return old
	}
	return ""
}

type Limit struct {
	Harness, Provider, Line string
	Account                 string
	Since, Until            time.Time
	Stopped                 []string
	Woken                   bool
	SupRef, SupLine         string
	SupUntil                time.Time
}

func (l Limit) Known() bool { return !l.Until.IsZero() }

func (l Limit) End() time.Time {
	if l.Known() {
		return l.Until
	}
	return l.Since.Add(UnknownHold)
}

func (l Limit) Active(now time.Time) bool { return now.Before(l.End()) }

func (l Limit) Label() string { return AccountLabel(l.Harness, l.Account) }

func scanLimit(row scanner) (Limit, error) {
	var l Limit
	var since, until, stopped, woken, supUntil string
	if err := row.Scan(&l.Harness, &l.Provider, &l.Account, &l.Line, &since, &until, &stopped, &woken, &l.SupRef, &l.SupLine, &supUntil); err != nil {
		return Limit{}, err
	}
	l.Since, _ = time.Parse(time.RFC3339Nano, since)
	if until != "" {
		l.Until, _ = time.Parse(time.RFC3339Nano, until)
	}
	if supUntil != "" {
		l.SupUntil, _ = time.Parse(time.RFC3339Nano, supUntil)
	}
	l.Stopped = strings.Fields(stopped)
	l.Woken = woken != ""
	return l, nil
}

const limitSelect = `SELECT harness, provider, account, line, since, until, stopped, woken_at, sup_ref, sup_line, sup_until FROM harness_limit`

func limitRows(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, where string, args ...any) ([]Limit, error) {
	rows, err := q.QueryContext(ctx, limitSelect+where+` ORDER BY harness, provider, account`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Limit
	for rows.Next() {
		l, err := scanLimit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

const limitKey = ` WHERE harness = ? AND provider = ? AND account = ?`

func accountOfRef(tx *sql.Tx, ref string) (string, error) {
	table, id := "attempt", strings.TrimPrefix(ref, "a")
	if rest, ok := strings.CutPrefix(ref, "s"); ok {
		table, id = "supervisor", rest
	}
	var account string
	err := tx.QueryRow(`SELECT account FROM `+table+` WHERE id = ?`, id).Scan(&account)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return limitAccount(account), err
}

func noteLimit(ctx context.Context, tx *sql.Tx, now time.Time, harness, provider, ref, line string, until time.Time) (changed bool, err error) {
	account, err := accountOfRef(tx, ref)
	if err != nil {
		return false, err
	}
	rows, err := limitRows(ctx, tx, limitKey, harness, provider, account)
	if err != nil {
		return false, err
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	untilText := ""
	if !until.IsZero() {
		untilText = until.UTC().Format(time.RFC3339Nano)
	}
	if len(rows) == 0 || !rows[0].Active(now) {
		_, err = tx.Exec(`INSERT INTO harness_limit(harness, provider, account, line, since, until, stopped, woken_at) VALUES (?, ?, ?, ?, ?, ?, ?, '')
			ON CONFLICT(harness, provider, account) DO UPDATE SET line = excluded.line, since = excluded.since, until = excluded.until, stopped = excluded.stopped, woken_at = ''`,
			harness, provider, account, cutStamp(line), stamp, untilText, ref)
		return true, err
	}
	l := rows[0]
	if l.Known() && (until.IsZero() || !until.After(l.Until)) {
		untilText = l.Until.UTC().Format(time.RFC3339Nano)
	}
	changed = !slices.Contains(l.Stopped, ref) || untilText != "" && (!l.Known() || until.After(l.Until))
	if !slices.Contains(l.Stopped, ref) {
		l.Stopped = append(l.Stopped, ref)
	}
	_, err = tx.Exec(`UPDATE harness_limit SET line = ?, since = ?, until = ?, stopped = ?`+limitKey,
		keptLine(l.Line, cutStamp(line)), stamp, untilText, strings.Join(l.Stopped, " "), harness, provider, account)
	return changed, err
}

func (s *Store) NoteAttemptLimited(ctx context.Context, id int64, line, provider string, until time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, id)
		if err != nil {
			return err
		}
		if !a.Live() {
			return fmt.Errorf("%w: attempt %s is %s", ErrConflict, AttemptRef(id), a.Status)
		}
		if err := emit(tx, s.stamp(), "attempt.limited", a.TaskID, AttemptRef(id)+": "+line); err != nil {
			return err
		}
		if _, err = noteLimit(ctx, tx, s.now(), a.Harness, provider, AttemptRef(id), line, until); err != nil {
			return err
		}
		it := RunnerItem{Name: "limited", Attempt: id, Detail: line}
		if !until.IsZero() {
			it.Until = until.UTC().Format(time.RFC3339)
		}
		return s.tell(tx, it)
	})
}

func (s *Store) NoteSupervisorLimited(ctx context.Context, id int64, harness, provider, line string, until time.Time) (stale bool, err error) {
	ref, now := SupervisorRef(id), s.now()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		account, err := accountOfRef(tx, ref)
		if err != nil {
			return err
		}
		rows, err := limitRows(ctx, tx, limitKey, harness, provider, account)
		if err != nil {
			return err
		}
		if len(rows) > 0 && rows[0].SupRef == ref && rows[0].SupLine == cutStamp(line) {
			l := rows[0]
			if !l.Active(now) || !l.SupUntil.IsZero() && !now.Before(l.SupUntil) {
				stale = true
				return nil
			}
			if slices.Contains(l.Stopped, ref) {
				return nil
			}
			stopped := append(slices.Clone(l.Stopped), ref)
			if _, err := tx.Exec(`UPDATE harness_limit SET stopped = ?`+limitKey, strings.Join(stopped, " "), harness, provider, account); err != nil {
				return err
			}
			return emit(tx, s.stamp(), "supervisor.limited", 0, ref+": "+line)
		}
		changed, err := noteLimit(ctx, tx, now, harness, provider, ref, line, until)
		if err != nil {
			return err
		}
		supUntil := until
		if supUntil.IsZero() {
			supUntil = now.Add(UnknownHold)
		}
		if _, err := tx.Exec(`UPDATE harness_limit SET sup_ref = ?, sup_line = ?, sup_until = ?`+limitKey, ref, cutStamp(line), supUntil.UTC().Format(time.RFC3339Nano), harness, provider, account); err != nil {
			return err
		}
		if !changed {
			return nil
		}
		return emit(tx, s.stamp(), "supervisor.limited", 0, ref+": "+line)
	})
	if err != nil {
		return false, err
	}
	return stale, nil
}

func (s *Store) NoteSupervisorLimitCleared(ctx context.Context, id int64, harness, provider string) error {
	ref := SupervisorRef(id)
	return s.tx(ctx, func(tx *sql.Tx) error {
		account, err := accountOfRef(tx, ref)
		if err != nil {
			return err
		}
		rows, err := limitRows(ctx, tx, limitKey, harness, provider, account)
		if err != nil || len(rows) == 0 || rows[0].SupRef != ref || rows[0].SupLine == "" {
			return err
		}
		if _, err := tx.Exec(`UPDATE harness_limit SET sup_line = ''`+limitKey, harness, provider, account); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "supervisor.limit_cleared", 0, ref+": "+rows[0].SupLine)
	})
}

func (s *Store) LiftLimit(ctx context.Context, harness, provider, ref, family string, began time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := s.now()
		account, err := accountOfRef(tx, ref)
		if err != nil {
			return err
		}
		rows, err := limitRows(ctx, tx, limitKey, harness, provider, account)
		if err != nil || len(rows) == 0 || !rows[0].Active(now) || !began.After(rows[0].Since) {
			return err
		}
		if scope := limitScope(rows[0].Line); scope != everyModel && (scope == "" || scope != family) {
			return nil
		}
		stamp, woken := now.UTC().Format(time.RFC3339Nano), ""
		if !rows[0].Known() {
			woken = stamp
		}
		if _, err := tx.Exec(`UPDATE harness_limit SET until = ?, woken_at = ?`+limitKey, stamp, woken, harness, provider, account); err != nil {
			return err
		}
		which := harness + " (" + provider + ")"
		if account != "" {
			which = AccountLabel(harness, account)
		}
		return emit(tx, stamp, "limit.lifted", 0, fmt.Sprintf("%s: %s ended a turn normally", which, ref))
	})
}

func (s *Store) EndedLimit(ctx context.Context, harness, account string) (time.Time, bool, error) {
	rows, err := limitRows(ctx, s.db, ` WHERE harness = ? AND account = ? AND`+realLimits, harness, limitAccount(account))
	if err != nil {
		return time.Time{}, false, err
	}
	now := s.now()
	var end time.Time
	for _, l := range rows {
		if l.Active(now) {
			return time.Time{}, false, nil
		}
		end = l.End()
	}
	return end, len(rows) > 0, nil
}

func stampedReset(line string) time.Time {
	_, stamp, _ := strings.Cut(line, " (~")
	t, _ := time.Parse(time.RFC3339, strings.TrimSuffix(stamp, ")"))
	return t
}

func cutStamp(line string) string {
	line, _, _ = strings.Cut(line, " (~")
	return line
}

func (s *Store) Limits(ctx context.Context) ([]Limit, error) {
	rows, err := limitRows(ctx, s.db, ` WHERE`+realLimits)
	if err != nil {
		return nil, err
	}
	now := s.now()
	live, err := s.liveRefs(ctx)
	if err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, l := range rows {
		if !l.Active(now) {
			continue
		}
		l.Stopped = slices.DeleteFunc(l.Stopped, func(ref string) bool { return !live[ref] })
		out = append(out, l)
	}
	return out, nil
}

func (s *Store) ActiveLimit(ctx context.Context, harness, account string) (Limit, bool, error) {
	rows, err := limitRows(ctx, s.db, ` WHERE harness = ? AND account = ? AND`+realLimits, harness, limitAccount(account))
	if err != nil {
		return Limit{}, false, err
	}
	now := s.now()
	var last Limit
	found := false
	for _, l := range rows {
		if l.Active(now) && (!found || l.End().After(last.End())) {
			last, found = l, true
		}
	}
	return last, found, nil
}

func (s *Store) liveRefs(ctx context.Context) (map[string]bool, error) {
	live := map[string]bool{}
	attempts, err := s.LiveAttempts(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range attempts {
		live[AttemptRef(a.ID)] = true
	}
	sup, ok, err := s.LiveSupervisor(ctx)
	if err != nil {
		return nil, err
	}
	if ok {
		live[SupervisorRef(sup.ID)] = true
	}
	return live, nil
}

func (s *Store) FireLimitResets(ctx context.Context, continues func(harness string) bool) ([]string, error) {
	now := s.now()
	rows, err := limitRows(ctx, s.db, ` WHERE woken_at = '' AND`+realLimits)
	if err != nil || !slices.ContainsFunc(rows, func(l Limit) bool { return !l.Active(now) }) {
		return nil, err
	}
	var fired []string
	err = s.tx(ctx, func(tx *sql.Tx) error {
		fired = nil
		rows, err := limitRows(ctx, tx, ` WHERE woken_at = '' AND`+realLimits)
		if err != nil {
			return err
		}
		for _, l := range rows {
			if l.Active(now) {
				continue
			}
			var waiting []string
			supervisor := ""
			if l.Known() {
				var lifted int
				if err := tx.QueryRow(`SELECT count(*) FROM event WHERE kind = 'limit.lifted' AND at = ?`, l.Until.UTC().Format(time.RFC3339Nano)).Scan(&lifted); err != nil {
					return err
				}
				for _, ref := range l.Stopped {
					switch {
					case strings.HasPrefix(ref, "a"):
						id, perr := strconv.ParseInt(ref[1:], 10, 64)
						if perr != nil {
							continue
						}
						a, err := getAttempt(tx, id)
						if err != nil || !a.Live() {
							continue
						}
						e, ok, err := lastAttemptEvent(ctx, tx, id)
						if err != nil {
							return err
						}
						if !ok || e.Kind != "attempt.limited" || e.Rule == RuleShare {
							continue
						}
						told := RunnerItem{Name: "reset", Attempt: id, Until: l.Until.UTC().Format(time.RFC3339)}
						if lifted == 0 && continues != nil && continues(a.Harness) {
							ref += continuesNote
							told.Status = "continues"
						}
						if err := s.tell(tx, told); err != nil {
							return err
						}
						waiting = append(waiting, ref)
					case strings.HasPrefix(ref, "s"):
						var status string
						id, perr := strconv.ParseInt(ref[1:], 10, 64)
						if perr != nil {
							continue
						}
						err := tx.QueryRow(`SELECT status FROM supervisor WHERE id = ?`, id).Scan(&status)
						if errors.Is(err, sql.ErrNoRows) {
							continue
						}
						if err != nil {
							return err
						}
						if status == AttemptRunning || status == AttemptLaunching {
							supervisor = ref
						}
					}
				}
			}
			if _, err := tx.Exec(`UPDATE harness_limit SET woken_at = ?`+limitKey, now.UTC().Format(time.RFC3339Nano), l.Harness, l.Provider, l.Account); err != nil {
				return err
			}
			if len(waiting) == 0 {
				continue
			}
			which := l.Harness + " (" + l.Provider + ")"
			if l.Account != "" {
				which = l.Label()
			}
			detail := which + " reset at " + l.Until.UTC().Format(time.RFC3339) + ": waiting " + strings.Join(waiting, ", ")
			if supervisor != "" {
				detail += "; supervisor " + supervisor
			}
			if err := emit(tx, now.UTC().Format(time.RFC3339Nano), "limit.reset", 0, detail); err != nil {
				return err
			}
			fired = append(fired, detail)
		}
		return nil
	})
	return fired, err
}
