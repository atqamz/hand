package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
)

func (s *Store) InitCache(ctx context.Context, fleetID, name string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO cache(only) VALUES (1) ON CONFLICT(only) DO NOTHING`)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO fleet(only, id, name, home) VALUES (1, ?, ?, ?)`, fleetID, name, s.home); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "fleet.created", 0, fleetID+" "+name)
	})
}

func (s *Store) PutProject(ctx context.Context, name, repo, settings string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := s.stamp()
		if _, err := tx.Exec(`INSERT INTO project(name, repo, settings, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(name) DO UPDATE SET repo = excluded.repo, settings = excluded.settings`, name, s.stored(repo), settings, now); err != nil {
			return err
		}
		return emit(tx, now, "project.added", 0, name)
	})
}

func (s *Store) PutTask(ctx context.Context, t Task) error {
	title, err := validTitle(t.Title)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := s.stamp()
		if _, err := tx.Exec(`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET project = excluded.project, title = excluded.title, goal = excluded.goal, updated_at = excluded.updated_at`,
			t.ID, t.Project, title, t.Goal, StatusActive, now, now); err != nil {
			return err
		}
		return emit(tx, now, "task.added", t.ID, "from the host")
	})
}

type cached struct {
	Attempt
	sent        string
	sentCleaned bool
	start       string
}

func (s *Store) Collect(ctx context.Context) error {
	return s.tx(ctx, s.collect)
}

func (s *Store) collect(tx *sql.Tx) error {
	var last, report int64
	if err := tx.QueryRow(`SELECT last, report FROM cache`).Scan(&last, &report); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT a.id, a.status, a.reason, a.cleaned_at, COALESCE(c.status, ?), COALESCE(c.cleaned, 0), COALESCE(o.created_at, '')
			FROM attempt a LEFT JOIN cache_attempt c ON c.id = a.id LEFT JOIN start_order o ON o.attempt = a.id
			WHERE c.id IS NULL OR c.status != a.status OR c.cleaned != (a.cleaned_at != '') ORDER BY a.id`, AttemptLaunching)
	if err != nil {
		return err
	}
	var changed []cached
	for rows.Next() {
		var c cached
		if err := rows.Scan(&c.ID, &c.Status, &c.Reason, &c.CleanedAt, &c.sent, &c.sentCleaned, &c.start); err != nil {
			rows.Close()
			return err
		}
		changed = append(changed, c)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var items []RunnerItem
	for _, c := range changed {
		if c.sent == AttemptLaunching && c.Status != AttemptLaunching && c.Status != AttemptFailed {
			items = append(items, RunnerItem{Kind: "running", Attempt: c.ID, StartCreatedAt: c.start})
		}
	}
	files, err := itemFiles(tx, report)
	if err != nil {
		return err
	}
	rows, err = tx.Query(`SELECT r.id, r.attempt_id, r.status, r.body, r.next, r.until_at, COALESCE(o.created_at, '')
			FROM report r LEFT JOIN start_order o ON o.attempt = r.attempt_id WHERE r.id > ? AND r.attempt_id IS NOT NULL ORDER BY r.id`, report)
	if err != nil {
		return err
	}
	for rows.Next() {
		it := RunnerItem{Kind: "report"}
		if err := rows.Scan(&report, &it.Attempt, &it.Status, &it.Body, &it.Next, &it.Until, &it.StartCreatedAt); err != nil {
			rows.Close()
			return err
		}
		it.Files = files[report]
		items = append(items, it)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, c := range changed {
		if !c.Live() && !slices.Contains([]string{AttemptFailed, AttemptExited, AttemptStopped, AttemptInterrupted}, c.sent) {
			items = append(items, RunnerItem{Kind: "ended", Attempt: c.ID, Status: c.Status, Detail: c.Reason, StartCreatedAt: c.start})
		}
		if c.CleanedAt != "" && !c.sentCleaned {
			items = append(items, RunnerItem{Kind: "cleaned", Attempt: c.ID, StartCreatedAt: c.start})
		}
		if _, err := tx.Exec(`INSERT INTO cache_attempt(id, status, cleaned) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET status = excluded.status, cleaned = excluded.cleaned`,
			c.ID, c.Status, c.CleanedAt != ""); err != nil {
			return err
		}
		if err := emit(tx, s.stamp(), "cache.noted", 0, AttemptRef(c.ID)+" "+c.Status); err != nil {
			return err
		}
	}
	if len(items) == 0 {
		return nil
	}
	if err := s.queue(tx, last, items); err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE cache SET report = ?`, report)
	return err
}

func (s *Store) queue(tx *sql.Tx, last int64, items []RunnerItem) error {
	for _, it := range items {
		last++
		it.Seq = last
		b, err := json.Marshal(it)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO outbox(seq, item) VALUES (?, ?)`, it.Seq, string(b)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE cache SET last = ?`, last); err != nil {
		return err
	}
	return emit(tx, s.stamp(), "cache.queued", 0, "through #"+strconv.FormatInt(last, 10))
}

var toldKinds = []string{"blocked", "working", "long", "limited", "turn_started", "sent", "keys"}

func (s *Store) tell(tx *sql.Tx, it RunnerItem) error {
	var one int
	if err := tx.QueryRow(`SELECT 1 FROM cache`).Scan(&one); errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if err := s.collect(tx); err != nil {
		return err
	}
	var last int64
	if err := tx.QueryRow(`SELECT last, COALESCE((SELECT created_at FROM start_order WHERE attempt = ?), '') FROM cache`, it.Attempt).Scan(&last, &it.StartCreatedAt); err != nil {
		return err
	}
	it.Kind = "noted"
	return s.queue(tx, last, []RunnerItem{it})
}

func outboxItems(tx *sql.Tx) ([]RunnerItem, error) {
	rows, err := tx.Query(`SELECT item FROM outbox ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunnerItem
	for rows.Next() {
		var text string
		var it RunnerItem
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(text), &it); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) Outbox(ctx context.Context) ([]RunnerItem, error) {
	var out []RunnerItem
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = outboxItems(tx)
		return err
	})
	return out, err
}

func (s *Store) Rebase(ctx context.Context, through int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var last int64
		if err := tx.QueryRow(`SELECT last FROM cache`).Scan(&last); err != nil {
			return err
		}
		if through <= last {
			res, err := tx.Exec(`DELETE FROM outbox WHERE seq <= ?`, through)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n > 0 {
				if err := emit(tx, s.stamp(), "cache.delivered", 0, "through #"+strconv.FormatInt(through, 10)); err != nil {
					return err
				}
			}
		}
		items, err := outboxItems(tx)
		if err != nil {
			return err
		}
		if len(items) == 0 && last == through || len(items) > 0 && items[0].Seq == through+1 {
			return nil
		}
		if _, err := tx.Exec(`DELETE FROM outbox`); err != nil {
			return err
		}
		if len(items) == 0 {
			if _, err := tx.Exec(`UPDATE cache SET last = ?`, through); err != nil {
				return err
			}
			return emit(tx, s.stamp(), "cache.delivered", 0, "through #"+strconv.FormatInt(through, 10))
		}
		return s.queue(tx, through, items)
	})
}

func (s *Store) Trim(ctx context.Context, kept int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM outbox WHERE seq <= ?`, kept)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return emit(tx, s.stamp(), "cache.delivered", 0, "through #"+strconv.FormatInt(kept, 10))
	})
}

func (s *Store) ClaimOrder(ctx context.Context, id int64, created string) (answer string, fresh bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		answer, fresh = "", false
		var of string
		err := tx.QueryRow(`SELECT created_at, answer FROM order_done WHERE id = ?`, id).Scan(&of, &answer)
		if err == nil && of == created {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO order_done(id, created_at, answer) VALUES (?, ?, '')
			ON CONFLICT(id) DO UPDATE SET created_at = excluded.created_at, answer = ''`, id, created); err != nil {
			return err
		}
		answer, fresh = "", true
		return emit(tx, s.stamp(), "cache.order", 0, OrderRef(id))
	})
	return answer, fresh, err
}

func (s *Store) ClaimStart(ctx context.Context, attempt int64, created string) (mine bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		mine = false
		var made bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM attempt WHERE id = ?)`, attempt).Scan(&made); err != nil {
			return err
		}
		if made {
			var of string
			err := tx.QueryRow(`SELECT created_at FROM start_order WHERE attempt = ?`, attempt).Scan(&of)
			mine = err == nil && of == created
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if _, err := tx.Exec(`INSERT INTO start_order(attempt, created_at) VALUES (?, ?)
			ON CONFLICT(attempt) DO UPDATE SET created_at = excluded.created_at`, attempt, created); err != nil {
			return err
		}
		mine = true
		return emit(tx, s.stamp(), "cache.start", 0, AttemptRef(attempt))
	})
	return mine, err
}

func (s *Store) ClaimedStart(ctx context.Context, attempt int64) (created string, err error) {
	return created, s.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT created_at FROM start_order WHERE attempt = ?), '')`, attempt).Scan(&created)
}

func (s *Store) FinishOrder(ctx context.Context, id int64, answer string, items ...RunnerItem) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE order_done SET answer = ? WHERE id = ?`, answer, id); err != nil {
			return err
		}
		if len(items) > 0 {
			if err := s.collect(tx); err != nil {
				return err
			}
			var last int64
			if err := tx.QueryRow(`SELECT last FROM cache`).Scan(&last); err != nil {
				return err
			}
			if err := s.queue(tx, last, items); err != nil {
				return err
			}
		}
		return emit(tx, s.stamp(), "cache.answered", 0, OrderRef(id))
	})
}
