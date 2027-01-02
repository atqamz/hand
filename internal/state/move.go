package state

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

type MoveCell struct {
	Table, Column, Ref string
	Absolute, Tilde    int
}

type MoveReport struct {
	From, To        string
	Froms           []string
	HomeSet         bool
	Name            string
	Cells           []MoveCell
	Absolute, Tilde int
	Hits            []MoveCell
	AfterAbsolute   int
	AfterTilde      int
	ForeignKeys     int
	Integrity       string
	MarkerSeq       int64
	EventSeq        int64
}

type moveTextColumn struct{ table, column string }

var moveRefs = map[string]string{
	"attempt":          "'a' || id",
	"decision":         "'d' || id",
	"device":           "'dev' || id",
	"event":            "'e' || seq",
	"fleet":            "'fleet'",
	"project":          "name",
	"project_grant":    "'g' || id",
	"report":           "'r' || id",
	"secret":           "name",
	"secret_use":       "'u' || id",
	"supervisor":       "'s' || id",
	"supervisor_input": "'i' || id",
	"supervisor_reply": "'y' || id",
	"task":             "'t' || id",
	"timer":            "'w' || id",
}

type moveQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type moveWriter interface {
	moveQueryer
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func OpenRead(path string) (*Store, error) {
	return openRead(path, "mode=ro")
}

func OpenReadImmutable(path string) (*Store, error) {
	return openRead(path, "mode=ro&immutable=1")
}

func openRead(path, mode string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+uriPath.Replace(path)+"?"+mode+"&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("%w: %s: %v", ErrInvalid, path, err)
	}
	switch {
	case v > SchemaVersion:
		_ = db.Close()
		return nil, fmt.Errorf("%w: %s has schema %d, newer than this hand (%d)", ErrInvalid, path, v, SchemaVersion)
	case v != 0 && v < MinSchemaVersion:
		_ = db.Close()
		return nil, tooOld(path+" has", v)
	}
	return &Store{db: db, now: time.Now, home: filepath.Dir(path), schema: v}, nil
}

// A read-only store does not migrate, so a column a later schema added reads as its default.
func (s *Store) readCompat(q string) string {
	if s.schema == 0 {
		return q
	}
	if s.schema < 52 {
		q = strings.Replace(q, "created_at, retired_at FROM project", "created_at, '' FROM project", 1)
		q = strings.Replace(q, " WHERE project NOT IN (SELECT name FROM project WHERE retired_at != '')", "", 1)
	}
	if s.schema < 50 {
		q = strings.Replace(q, ", account, spare, ", ", account, 0, ", 1)
	}
	if s.schema < 48 {
		q = strings.Replace(q, ", effort, account, ", ", effort, '', ", 1)
	}
	if s.schema < 44 {
		q = strings.Replace(q, ", reader, kept,", ", 0, kept,", 1)
	}
	if s.schema < 39 {
		q = strings.Replace(q, ", resume_hold FROM supervisor", ", '' FROM supervisor", 1)
	}
	if s.schema < 38 {
		q = strings.Replace(q, ", kept, runner_id FROM attempt", ", kept, 0 FROM attempt", 1)
	}
	return q
}

func (s *Store) PlanHome(ctx context.Context, from, to string) (MoveReport, error) {
	rep := MoveReport{From: from, To: to}
	name, err := fleetName(ctx, s.db)
	if err != nil {
		return rep, err
	}
	rep.Name = moveTargetName(name, from, to)
	pass, err := moveScan(ctx, s.db, []string{from}, to, userHome(), false, true)
	rep.Cells, rep.Absolute, rep.Tilde = pass.Cells, pass.Absolute, pass.Tilde
	rep.Hits = pass.Hits
	rep.AfterAbsolute = len(rep.Hits)
	return rep, err
}

func (s *Store) PlanAdopt(ctx context.Context, froms []string, to string) (MoveReport, error) {
	rep := MoveReport{Froms: froms, To: to}
	pass, err := moveScan(ctx, s.db, froms, to, userHome(), false, false)
	rep.Cells, rep.Absolute, rep.Tilde = pass.Cells, pass.Absolute, pass.Tilde
	rep.Hits = pass.Hits
	rep.AfterAbsolute = len(rep.Hits)
	if err == nil && len(rep.Hits) == 0 {
		err = s.rehearseAdopt(ctx, froms, to)
	}
	return rep, err
}

func (s *Store) rehearseAdopt(ctx context.Context, froms []string, to string) error {
	dir, err := os.MkdirTemp("", "hand-adopt-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "hand.db")
	if err := s.Backup(ctx, path); err != nil {
		return err
	}
	c, err := Open(path, s.now)
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Adopt(ctx, froms, to)
	return err
}

func (s *Store) Adopt(ctx context.Context, froms []string, to string) (MoveReport, error) {
	rep := MoveReport{Froms: froms, To: to}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		name, err := fleetName(ctx, tx)
		if err != nil {
			return err
		}
		rep.Name = name
		if err := s.rewriteTx(ctx, tx, froms, to, &rep, nil, false); err != nil {
			return err
		}
		if len(rep.Cells) == 0 && !rep.HomeSet {
			return nil
		}
		rep.EventSeq, err = adoptEvent(tx, s.stamp(), froms, to, rep)
		return err
	})
	return rep, err
}

func (s *Store) MoveHome(ctx context.Context, from, to string) (MoveReport, error) {
	return s.moveHome(ctx, from, to, false, nil)
}

func (s *Store) RewriteHome(ctx context.Context, from, to string) (MoveReport, error) {
	return s.moveHome(ctx, from, to, true, nil)
}

func (s *Store) moveHome(ctx context.Context, from, to string, inPlace bool, after func(moveWriter) error) (MoveReport, error) {
	rep := MoveReport{From: from, To: to}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var recorded string
		if err := tx.QueryRowContext(ctx, `SELECT home FROM fleet`).Scan(&recorded); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNoFleet
			}
			return err
		}
		if recorded != "" && !sameHome(recorded, from) {
			return fmt.Errorf("%w: the database records this fleet's home as %s, not %s; nothing changed", ErrConflict, recorded, from)
		}
		name, err := fleetName(ctx, tx)
		if err != nil {
			return err
		}
		rep.Name = moveTargetName(name, from, to)
		if rep.Name != name {
			if _, err := renameFleet(ctx, tx, s.stamp(), rep.Name); err != nil {
				return err
			}
		}
		if err := s.rewriteTx(ctx, tx, []string{from}, to, &rep, after, true); err != nil {
			return err
		}
		if inPlace {
			rep.EventSeq, err = moveEvent(tx, s.stamp(), from, to)
		} else {
			rep.MarkerSeq, err = moveMarker(tx, s.stamp(), from, to)
		}
		return err
	})
	return rep, err
}

func (s *Store) rewriteTx(ctx context.Context, tx *sql.Tx, froms []string, to string, rep *MoveReport, after func(moveWriter) error, strict bool) error {
	cols, err := moveColumns(ctx, tx)
	if err != nil {
		return err
	}
	pass, err := moveScanColumns(ctx, tx, cols, froms, to, userHome(), true, strict)
	if err != nil {
		return err
	}
	rep.Cells, rep.Absolute, rep.Tilde = pass.Cells, pass.Absolute, pass.Tilde
	hits := pass.Hits
	rescan := after != nil
	if after != nil {
		if err := after(tx); err != nil {
			return err
		}
	} else if rescan, err = moveHasRewriteTriggers(ctx, tx); err != nil {
		return err
	}
	if rescan {
		hits, err = moveHitsColumns(ctx, tx, cols, froms, to, userHome(), strict)
		if err != nil {
			return err
		}
	}
	if len(hits) != 0 {
		return fmt.Errorf("%w: the move verification found %d old home path(s) after the rewrite: %s; edit them to name %s by hand in %s, then run again; nothing changed", ErrConflict, len(hits), moveHitList(hits), to, filepath.Join(s.home, "hand.db"))
	}
	rep.Hits, rep.AfterAbsolute = hits, len(hits)
	if err := moveChecks(ctx, tx, rep); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE fleet SET home = ? WHERE home = ''`, to)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	rep.HomeSet = n > 0
	return err
}

func moveHasRewriteTriggers(ctx context.Context, q moveQueryer) (bool, error) {
	var one int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM sqlite_master WHERE type = 'trigger' AND name NOT LIKE '%\_fts\_%' ESCAPE '\' LIMIT 1`).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func fleetName(ctx context.Context, q moveQueryer) (string, error) {
	var name, home string
	err := q.QueryRowContext(ctx, `SELECT name, home FROM fleet`).Scan(&name, &home)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoFleet
	}
	return name, err
}

func moveTargetName(name, from, to string) string {
	if moveNameEqual(name, filepath.Base(from), foldHome()) {
		return filepath.Base(to)
	}
	return name
}

func moveNameEqual(a, b string, fold bool) bool {
	if fold {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func moveMarker(tx *sql.Tx, at, from, to string) (int64, error) {
	res, err := tx.Exec(`INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'fleet.moving', NULL, ?)`, at, moveDetail(from, to))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func moveEvent(tx *sql.Tx, at, from, to string) (int64, error) {
	res, err := tx.Exec(`INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'fleet.moved', NULL, ?)`, at, moveDetail(from, to))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func adoptEvent(tx *sql.Tx, at string, froms []string, to string, rep MoveReport) (int64, error) {
	b, _ := json.Marshal(struct {
		From        []string `json:"from"`
		To          string   `json:"to"`
		Cells       int      `json:"cells"`
		Occurrences int      `json:"occurrences"`
	}{froms, to, len(rep.Cells), rep.Absolute + rep.Tilde})
	res, err := tx.Exec(`INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'fleet.adopted', NULL, ?)`, at, string(b))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func moveDetail(from, to string) string {
	b, _ := json.Marshal(struct {
		From string `json:"from"`
		To   string `json:"to"`
	}{from, to})
	return string(b)
}

func moveSplit(detail string) (string, string, bool) {
	var v struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.Unmarshal([]byte(detail), &v); err != nil || v.From == "" || v.To == "" {
		return "", "", false
	}
	return v.From, v.To, true
}

func adoptSplit(detail string) (string, string, bool) {
	var v struct {
		From []string `json:"from"`
		To   string   `json:"to"`
	}
	if err := json.Unmarshal([]byte(detail), &v); err != nil || len(v.From) == 0 || v.To == "" {
		return "", "", false
	}
	return strings.Join(v.From, ", "), v.To, true
}

func (s *Store) PendingMove(ctx context.Context) (from, to string, ok bool, err error) {
	return pendingMove(ctx, s.db)
}

func pendingMove(ctx context.Context, q moveQueryer) (from, to string, ok bool, err error) {
	rows, err := q.QueryContext(ctx, `SELECT seq, kind, detail FROM event WHERE kind IN ('fleet.moving', 'fleet.moved') ORDER BY seq DESC`)
	if err != nil {
		return "", "", false, err
	}
	defer rows.Close()
	var moving, moved int64
	var detail string
	for rows.Next() {
		var seq int64
		var kind, d string
		if err := rows.Scan(&seq, &kind, &d); err != nil {
			return "", "", false, err
		}
		switch {
		case kind == "fleet.moved" && moved == 0:
			moved = seq
		case kind == "fleet.moving" && moving == 0:
			moving, detail = seq, d
		}
	}
	if err := rows.Err(); err != nil {
		return "", "", false, err
	}
	if moving == 0 || moving < moved {
		return "", "", false, nil
	}
	from, to, ok = moveSplit(detail)
	if !ok {
		return "", "", false, fmt.Errorf("%w: event e%d (fleet.moving) does not name a move: %q", ErrInvalid, moving, detail)
	}
	return from, to, true, nil
}

func (s *Store) MovedSince(ctx context.Context, at time.Time) (from, to string, moved bool, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, kind, detail FROM event WHERE kind IN ('fleet.moved', 'fleet.adopted') ORDER BY seq`)
	if err != nil {
		return "", "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var stamp, kind, detail string
		if err := rows.Scan(&stamp, &kind, &detail); err != nil {
			return "", "", false, err
		}
		when, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return "", "", false, fmt.Errorf("%w: event %s does not name a time: %q", ErrInvalid, kind, stamp)
		}
		if !when.After(at) {
			continue
		}
		from, to, moved = moveSplit(detail)
		if kind == "fleet.adopted" {
			from, to, moved = adoptSplit(detail)
		}
		if !moved {
			return "", "", false, fmt.Errorf("%w: event %s does not name a move: %q", ErrInvalid, kind, detail)
		}
		return from, to, true, nil
	}
	return "", "", false, rows.Err()
}

func (s *Store) ConfirmMove(ctx context.Context, from, to string) (int64, error) {
	var seq int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		pf, pt, pending, err := pendingMove(ctx, tx)
		if err != nil {
			return err
		}
		if !pending {
			var detail string
			if err := tx.QueryRowContext(ctx, `SELECT seq, detail FROM event WHERE kind = 'fleet.moved' ORDER BY seq DESC LIMIT 1`).Scan(&seq, &detail); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("%w: no move is pending", ErrConflict)
				}
				return err
			}
			pf, pt, ok := moveSplit(detail)
			if !ok || !sameHome(pf, from) || !sameHome(pt, to) {
				return fmt.Errorf("%w: no move from %s to %s is pending", ErrConflict, from, to)
			}
			return nil
		}
		if !sameHome(pf, from) || !sameHome(pt, to) {
			return fmt.Errorf("%w: the pending move is %s -> %s, not %s -> %s; nothing changed", ErrConflict, pf, pt, from, to)
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'fleet.moved', NULL, ?)`, s.stamp(), moveDetail(from, to))
		if err != nil {
			return err
		}
		if seq, err = res.LastInsertId(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE fleet SET home = ?`, to)
		return err
	})
	return seq, err
}

func (s *Store) VerifyHome(ctx context.Context, from, to string) ([]MoveCell, error) {
	return moveHits(ctx, s.db, []string{from}, to, userHome(), true)
}

func moveChecks(ctx context.Context, tx *sql.Tx, rep *MoveReport) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	broken := 0
	for rows.Next() {
		broken++
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if broken != 0 {
		return fmt.Errorf("%w: the move left %d broken foreign key(s); nothing changed", ErrConflict, broken)
	}
	rep.ForeignKeys = broken
	var check string
	if err := tx.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return fmt.Errorf("%w: the move verification integrity_check: %s; nothing changed", ErrConflict, check)
	}
	rep.Integrity = check
	return nil
}

func moveColumns(ctx context.Context, q moveQueryer) ([]moveTextColumn, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.name, p.name FROM sqlite_master AS m, pragma_table_info(m.name) AS p
		WHERE m.type = 'table' AND p.type = 'TEXT' AND m.name NOT LIKE 'sqlite_%'
		ORDER BY m.name, p.cid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []moveTextColumn
	for rows.Next() {
		var c moveTextColumn
		if err := rows.Scan(&c.table, &c.column); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

const moveBatch = 512

type moveRow struct {
	rowid  int64
	ref    string
	values []sql.NullString
}

type moveTable struct {
	name    string
	columns []string
}

func moveTables(cols []moveTextColumn) []moveTable {
	var tables []moveTable
	for _, c := range cols {
		if len(tables) == 0 || tables[len(tables)-1].name != c.table {
			tables = append(tables, moveTable{name: c.table})
		}
		t := &tables[len(tables)-1]
		t.columns = append(t.columns, c.column)
	}
	return tables
}

func moveBatchSize(cols int) int {
	if cols < 1 {
		return moveBatch
	}
	if n := moveBatch / cols; n >= 1 {
		return n
	}
	return 1
}

func moveQueryRows(ctx context.Context, q moveQueryer, query string, cols int, args ...any) ([]moveRow, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var found []moveRow
	for rows.Next() {
		r := moveRow{values: make([]sql.NullString, cols)}
		dest := make([]any, cols+2)
		dest[0], dest[1] = &r.rowid, &r.ref
		for i := range r.values {
			dest[i+2] = &r.values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			_ = rows.Close()
			return nil, err
		}
		found = append(found, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return found, rows.Err()
}

type movePass struct {
	Cells           []MoveCell
	Absolute, Tilde int
	Hits            []MoveCell
}

func moveScan(ctx context.Context, q moveWriter, froms []string, to, home string, apply, strict bool) (movePass, error) {
	cols, err := moveColumns(ctx, q)
	if err != nil {
		return movePass{}, err
	}
	return moveScanColumns(ctx, q, cols, froms, to, home, apply, strict)
}

func moveValue(v sql.NullString) string {
	if v.Valid {
		return v.String
	}
	return ""
}

type moveChange struct {
	rowid int64
	value string
	cell  MoveCell
}

func moveScanColumns(ctx context.Context, q moveWriter, cols []moveTextColumn, froms []string, to, home string, apply, strict bool) (movePass, error) {
	var pass movePass
	patterns := moveHitAll(froms, to, home, strict)
	fold := foldHome()
	for _, table := range moveTables(cols) {
		changes := make([][]moveChange, len(table.columns))
		hits := make([][]MoveCell, len(table.columns))
		var refs map[int64]string
		if table.name == "project" {
			refs = make(map[int64]string)
		}
		limit := moveBatchSize(len(table.columns))
		query := moveTableQuery(table)
		last := int64(-1 << 63)
		for {
			found, err := moveQueryRows(ctx, q, query, len(table.columns), last, limit)
			if err != nil {
				return pass, err
			}
			for _, r := range found {
				for ci, raw := range r.values {
					value := moveValue(raw)
					column := table.columns[ci]
					ref := r.ref
					if apply && refs != nil {
						if renamed, ok := refs[r.rowid]; ok {
							ref = renamed
						}
					}
					out, absolute, tilde := value, 0, 0
					for _, from := range froms {
						var a, t int
						out, a, t = rewriteHome(out, from, to, home)
						absolute, tilde = absolute+a, tilde+t
					}
					if apply && column == "name" && refs != nil && out != value {
						refs[r.rowid] = out
					}
					if out != value {
						changes[ci] = append(changes[ci], moveChange{
							rowid: r.rowid,
							value: out,
							cell:  MoveCell{Table: table.name, Column: column, Ref: ref, Absolute: absolute, Tilde: tilde},
						})
					}
					if !moveIsTo(out, to) && countHits(out, patterns, fold) > 0 {
						hitRef := ref
						if apply && table.name == "project" && column == "name" && out != value {
							hitRef = out
						}
						hits[ci] = append(hits[ci], MoveCell{Table: table.name, Column: column, Ref: hitRef})
					}
				}
			}
			if len(found) < limit {
				break
			}
			last = found[len(found)-1].rowid
		}
		for ci, column := range table.columns {
			for _, change := range changes[ci] {
				if apply {
					if _, err := q.ExecContext(ctx, `UPDATE `+quoteIdent(table.name)+` SET `+quoteIdent(column)+` = ? WHERE rowid = ?`, change.value, change.rowid); err != nil {
						return pass, fmt.Errorf("%w: rewriting %s.%s of %s to name %s failed: %v; edit that cell by hand so the rewritten value fits, then run again; nothing changed", ErrConflict, table.name, column, change.cell.Ref, to, err)
					}
				}
				pass.Cells = append(pass.Cells, change.cell)
				pass.Absolute += change.cell.Absolute
				pass.Tilde += change.cell.Tilde
			}
			pass.Hits = append(pass.Hits, hits[ci]...)
		}
	}
	return pass, nil
}

func moveHits(ctx context.Context, q moveQueryer, froms []string, to, home string, strict bool) ([]MoveCell, error) {
	if len(moveHitAll(froms, to, home, strict)) == 0 {
		return nil, nil
	}
	cols, err := moveColumns(ctx, q)
	if err != nil {
		return nil, err
	}
	return moveHitsColumns(ctx, q, cols, froms, to, home, strict)
}

func moveHitsColumns(ctx context.Context, q moveQueryer, cols []moveTextColumn, froms []string, to, home string, strict bool) ([]MoveCell, error) {
	patterns := moveHitAll(froms, to, home, strict)
	if len(patterns) == 0 {
		return nil, nil
	}
	fold := foldHome()
	var hits []MoveCell
	for _, table := range moveTables(cols) {
		order := make(map[string]int, len(table.columns))
		for i, column := range table.columns {
			order[column] = i
		}
		query := moveTableQuery(table)
		limit := moveBatchSize(len(table.columns))
		hitStart := len(hits)
		last := int64(-1 << 63)
		for {
			found, err := moveQueryRows(ctx, q, query, len(table.columns), last, limit)
			if err != nil {
				return nil, err
			}
			for _, r := range found {
				for ci, raw := range r.values {
					value := moveValue(raw)
					if moveIsTo(value, to) {
						continue
					}
					if countHits(value, patterns, fold) > 0 {
						hits = append(hits, MoveCell{Table: table.name, Column: table.columns[ci], Ref: r.ref})
					}
				}
			}
			if len(found) < limit {
				break
			}
			last = found[len(found)-1].rowid
		}
		slices.SortStableFunc(hits[hitStart:], func(a, b MoveCell) int {
			return cmp.Compare(order[a.Column], order[b.Column])
		})
	}
	return hits, nil
}

func moveTableQuery(table moveTable) string {
	selected := make([]string, len(table.columns))
	for i, column := range table.columns {
		selected[i] = quoteIdent(column)
	}
	return `SELECT rowid, ` + moveRef(table.name) + `, ` + strings.Join(selected, ", ") +
		` FROM ` + quoteIdent(table.name) + ` WHERE rowid > ?` + moveHistory(table.name) + ` ORDER BY rowid LIMIT ?`
}

func moveHitList(hits []MoveCell) string {
	const max = 20
	parts := make([]string, 0, min(len(hits), max))
	for i, h := range hits {
		if i == max {
			parts = append(parts, fmt.Sprintf("and %d more", len(hits)-max))
			break
		}
		parts = append(parts, h.Table+"."+h.Column+" "+h.Ref)
	}
	return strings.Join(parts, ", ")
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func moveRef(table string) string {
	if ref := moveRefs[table]; ref != "" {
		return ref
	}
	return "'rowid ' || rowid"
}

func moveHistory(table string) string {
	if table == "event" {
		return ` AND kind NOT IN ('fleet.moved', 'fleet.moving', 'fleet.adopted')`
	}
	return ""
}

type movePattern struct {
	text, target, sep string
	tilde             bool
}

func moveHitAll(froms []string, to, home string, strict bool) []string {
	var out []string
	for _, from := range froms {
		out = append(out, moveHitPatterns(from, to, home, strict)...)
	}
	return out
}

func moveHitPatterns(from, to, home string, strict bool) []string {
	tilde := strict
	if !strict {
		_, tilde = homeChild(from, home)
	}
	ps := movePatterns(from, to, home, tilde)
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.text
	}
	return out
}

func movePatterns(from, to, home string, tilde bool) []movePattern {
	var ps []movePattern
	add := func(text, target string, tilde bool, sep ...string) {
		if text == "" || text == target {
			return
		}
		for _, have := range ps {
			if have.text == text {
				return
			}
		}
		p := movePattern{text: text, target: target, tilde: tilde}
		if len(sep) > 0 {
			p.sep = sep[0]
		}
		ps = append(ps, p)
	}
	var addSpellings func(path, target string)
	addSpellings = func(path, target string) {
		if windowsPath(path) && strings.Contains(path, "/") {
			backTarget := target
			if windowsPath(target) {
				backTarget = strings.ReplaceAll(target, "/", `\`)
			}
			addSpellings(strings.ReplaceAll(path, "/", `\`), backTarget)
		}
		cross := windowsPath(path) && !windowsPath(target)
		sep := func(s string) string {
			if cross {
				return s
			}
			return ""
		}
		add(path, target, false, sep(`\`))
		if escaped := escapeBackslashes(path); escaped != path {
			add(escaped, escapeBackslashes(target), false, sep(`\\`))
		}
		slash, slashTarget := toSlash(path), toSlash(target)
		if slash != path {
			add(slash, slashTarget, false)
			if escaped := escapeBackslashes(slash); escaped != slash {
				add(escaped, escapeBackslashes(slashTarget), false)
			}
		}
		if strings.Contains(path, "/") {
			add(strings.ReplaceAll(path, "/", `\u002f`), strings.ReplaceAll(target, "/", `\u002f`), false)
			add(strings.ReplaceAll(path, "/", `\u002F`), strings.ReplaceAll(target, "/", `\u002F`), false)
			add(strings.ReplaceAll(path, "/", `\/`), strings.ReplaceAll(target, "/", `\/`), false)
		}
		if slash != path && strings.Contains(slash, "/") {
			add(strings.ReplaceAll(slash, "/", `\u002f`), strings.ReplaceAll(slashTarget, "/", `\u002f`), false)
			add(strings.ReplaceAll(slash, "/", `\u002F`), strings.ReplaceAll(slashTarget, "/", `\u002F`), false)
			add(strings.ReplaceAll(slash, "/", `\/`), strings.ReplaceAll(slashTarget, "/", `\/`), false)
		}
		add("file://"+path, "file://"+target, false)
		if slash != path {
			add("file://"+slash, "file://"+slashTarget, false)
			fileTarget := "file:///" + slashTarget
			if strings.HasPrefix(slashTarget, "/") {
				fileTarget = "file://" + slashTarget
			}
			add("file:///"+slash, fileTarget, false)
		}
	}
	addSpellings(from, to)
	if flipped := flipDrive(from); flipped != "" && !foldHome() {
		addSpellings(flipped, to)
	}
	if alias, ok := homeAlias(from, home); ok {
		addSpellings(alias, to)
	}
	if base := moveBase(from); tilde && base != "" {
		target := to
		if newBase, ok := homeChild(to, home); ok {
			target = "~/" + newBase
		}
		add("~/"+base, target, true)
		add(`~\/`+base, slashEscaped(target, `\/`), true)
		add(`~\u002f`+base, slashEscaped(target, `\u002f`), true)
		add(`~\u002F`+base, slashEscaped(target, `\u002F`), true)
		if foldHome() {
			add(`~\`+base, target, true)
			add(`~\\`+base, escapeBackslashes(target), true)
		}
	}
	return ps
}

func windowsPath(p string) bool {
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z')
}

func toSlash(p string) string {
	if foldHome() || windowsPath(p) {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

func flipDrive(p string) string {
	if !windowsPath(p) || p[1] != ':' {
		return ""
	}
	c := p[0]
	if c >= 'a' && c <= 'z' {
		c -= 'a' - 'A'
	} else {
		c += 'a' - 'A'
	}
	return string(c) + p[1:]
}

func slashEscaped(target, escape string) string {
	return strings.ReplaceAll(escapeBackslashes(target), "/", escape)
}

func moveBase(p string) string {
	b := filepath.Base(filepath.Clean(p))
	if b == "" || b == "." || b == string(filepath.Separator) {
		return ""
	}
	return b
}

func rewriteHome(s, from, to, home string) (string, int, int) {
	if s == "" || from == "" || moveIsTo(s, to) {
		return s, 0, 0
	}
	out := s
	absolute, tilde := 0, 0
	fold := foldHome()
	jsonCell := runtime.GOOS == "windows" && json.Valid([]byte(s))
	_, named := homeChild(from, home)
	for _, p := range movePatterns(from, to, home, named) {
		target := p.target
		if jsonCell && p.tilde && !strings.Contains(p.text, `\`) {
			target = escapeBackslashes(target)
		}
		var n int
		out, n = replacePathSep(out, p.text, target, fold, p.sep)
		if p.tilde {
			tilde += n
		} else {
			absolute += n
		}
	}
	return out, absolute, tilde
}

func moveIsTo(v, to string) bool {
	if v == to {
		return true
	}
	return foldHome() && sameHome(v, to)
}

func replacePathSep(s, from, to string, fold bool, sep string) (string, int) {
	if s == "" || from == "" {
		return s, 0
	}
	hay, needle := s, from
	if fold {
		hay, needle = foldASCII(s), foldASCII(from)
	}
	var b strings.Builder
	b.Grow(len(s))
	last, n := 0, 0
	for i := 0; ; {
		j := strings.Index(hay[i:], needle)
		if j < 0 {
			break
		}
		j += i
		end := j + len(needle)
		if (j == 0 || !moveLead(s[j-1])) && pathEnd(s, end) {
			b.WriteString(s[last:j])
			b.WriteString(to)
			if sep != "" {
				end = slashTail(&b, s, end, sep)
			}
			last, n = end, n+1
		}
		i = end
	}
	b.WriteString(s[last:])
	return b.String(), n
}

func slashTail(b *strings.Builder, s string, i int, sep string) int {
	for i < len(s) {
		switch {
		case strings.HasPrefix(s[i:], sep):
			b.WriteByte('/')
			i += len(sep)
		case moveName(s[i]) || s[i] == '/':
			b.WriteByte(s[i])
			i++
		default:
			return i
		}
	}
	return i
}

func countHits(s string, patterns []string, fold bool) int {
	if fold {
		s = foldASCII(s)
	}
	n := 0
	for _, p := range patterns {
		if fold {
			p = foldASCII(p)
		}
		n += countPath(s, p)
	}
	return n
}

func countPath(s, pattern string) int {
	if s == "" || pattern == "" {
		return 0
	}
	n := 0
	for i := 0; ; {
		j := strings.Index(s[i:], pattern)
		if j < 0 {
			return n
		}
		j += i
		end := j + len(pattern)
		if (j == 0 || !moveLead(s[j-1])) && pathEnd(s, end) {
			n++
		}
		i = end
	}
}

func moveName(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '_' || c == '-' || c == '.' || c == '+':
		return true
	}
	return c >= 0x80
}

func moveGlue(c byte) bool { return moveName(c) || c == ' ' }

func pathEnd(s string, end int) bool {
	if end == len(s) {
		return true
	}
	if c := s[end]; c != '.' {
		return !moveGlue(c)
	}
	if end+1 == len(s) {
		return true
	}
	switch s[end+1] {
	case ' ', '\t', '\n', '\r':
		return true
	}
	c := s[end+1]
	return !moveGlue(c) && c != '/' && c != '\\'
}

func moveLead(c byte) bool {
	return moveName(c) || c == '/' || c == '\\' || c == '~'
}

func foldHome() bool { return runtime.GOOS == "windows" }

func foldASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func escapeBackslashes(s string) string { return strings.ReplaceAll(s, `\`, `\\`) }

func sameHome(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if foldHome() {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func userHome() string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(h); err == nil {
		h = real
	}
	return filepath.Clean(h)
}

func homeChild(p, home string) (string, bool) {
	if p == "" || home == "" {
		return "", false
	}
	p, home = filepath.Clean(p), filepath.Clean(home)
	base := filepath.Base(p)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "", false
	}
	if !sameHome(filepath.Dir(p), home) {
		return "", false
	}
	return base, true
}

func homeAlias(from, home string) (string, bool) {
	raw, err := os.UserHomeDir()
	if err != nil || raw == "" || !filepath.IsAbs(raw) || sameHome(raw, home) {
		return "", false
	}
	rel, err := filepath.Rel(home, from)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.Join(raw, rel), true
}
