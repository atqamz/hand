package state

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/atqamz/hand/internal/fsx"
)

const (
	lastPlanSchema = 44
	planExportRule = "plan.export"
)

type planRow struct {
	taskID    int64
	revision  int
	body      string
	createdAt string
}

func exportPlans(tx *sql.Tx, home, now string) error {
	plans, err := planRows(tx)
	if err != nil || len(plans) == 0 {
		return err
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "plans")
	if err := fsx.MkdirBelow(home, dir, 0o700); err != nil {
		return err
	}
	for _, p := range plans {
		path, err := writePlan(dir, fmt.Sprintf("%s-p%d", TaskRef(p.taskID), p.revision), []byte(p.body))
		if err != nil {
			return err
		}
		var have int
		if err := tx.QueryRow(`SELECT count(*) FROM event WHERE kind = 'task.delivered' AND task_id = ? AND detail = ?`, p.taskID, path).Scan(&have); err != nil {
			return err
		}
		if have > 0 {
			continue
		}
		if err := emitRule(tx, p.createdAt, "task.delivered", p.taskID, path, planExportRule); err != nil {
			return err
		}
	}
	for _, d := range []string{dir, home} {
		if err := fsx.SyncDir(d); err != nil {
			return err
		}
	}
	return emit(tx, now, "plan.exported", 0, fmt.Sprintf("%d plan revisions are files in %s", len(plans), dir))
}

func planRows(tx *sql.Tx) ([]planRow, error) {
	rows, err := tx.Query(`SELECT task_id, revision, body, created_at FROM plan ORDER BY task_id, revision`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var plans []planRow
	for rows.Next() {
		var p planRow
		if err := rows.Scan(&p.taskID, &p.revision, &p.body, &p.createdAt); err != nil {
			return nil, err
		}
		plans = append(plans, p)
	}
	return plans, rows.Err()
}

func writePlan(dir, name string, body []byte) (string, error) {
	for n := 1; ; n++ {
		path := filepath.Join(dir, name+".md")
		if n > 1 {
			path = filepath.Join(dir, fmt.Sprintf("%s-%d.md", name, n))
		}
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return path, fsx.WriteFile(path, 0o600, func(w io.Writer) error { _, err := w.Write(body); return err })
		}
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || info.Size() != int64(len(body)) {
			continue
		}
		have, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if bytes.Equal(have, body) {
			return path, nil
		}
	}
}
