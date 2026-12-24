package state

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"
)

type TypedWake struct {
	Seq, From, To int64
	At            time.Time
}

func (s *Store) UnansweredWake(ctx context.Context, sup Supervisor, after int64) (TypedWake, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, at, detail FROM event e WHERE kind = 'supervisor.delivered' AND seq > ? AND detail LIKE 'wake to % after %'
		AND NOT EXISTS (SELECT 1 FROM supervisor_reply r WHERE r.supervisor_id = ? AND julianday(r.at) > julianday(e.at))
		ORDER BY seq`, after, sup.ID)
	if err != nil {
		return TypedWake{}, false, err
	}
	defer rows.Close()
	var w TypedWake
	for rows.Next() {
		var at, detail string
		if err := rows.Scan(&w.Seq, &at, &detail); err != nil {
			return TypedWake{}, false, err
		}
		to, from, _ := strings.Cut(strings.TrimPrefix(detail, "wake to "), " after ")
		if w.To, err = strconv.ParseInt(to, 10, 64); err != nil {
			return TypedWake{}, false, err
		}
		if !w.At.IsZero() {
			continue
		}
		if w.From, err = strconv.ParseInt(from, 10, 64); err != nil {
			return TypedWake{}, false, err
		}
		if w.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return TypedWake{}, false, err
		}
	}
	return w, w.Seq != 0 && w.To == sup.WakeCursor, rows.Err()
}

func (s *Store) ResendWake(ctx context.Context, supervisorID int64, w TypedWake) (bool, error) {
	sent := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE supervisor SET wake_cursor = ? WHERE id = ? AND wake_cursor = ?`, w.From, supervisorID, w.To)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if sent = n > 0; err != nil || !sent {
			return err
		}
		return emit(tx, s.stamp(), "supervisor.unheard", 0, SupervisorRef(supervisorID)+": no turn followed the wake to "+strconv.FormatInt(w.To, 10))
	})
	return sent && err == nil, err
}
