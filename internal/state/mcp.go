package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const MCPNone = "none"

type ProjectMCP struct {
	Name string
	Set  string
}

type MCPDefaults struct {
	Fleet    string
	Projects []ProjectMCP
}

func (d MCPDefaults) Project(name string) string {
	for _, p := range d.Projects {
		if p.Name == name {
			return p.Set
		}
	}
	return ""
}

func ValidMCPDefault(set string) bool {
	return set == MCPNone || ValidProjectName(set)
}

func (s *Store) MCPDefaults(ctx context.Context) (MCPDefaults, error) {
	var d MCPDefaults
	if err := s.db.QueryRowContext(ctx, `SELECT mcp FROM fleet`).Scan(&d.Fleet); errors.Is(err, sql.ErrNoRows) {
		return d, errNoFleet
	} else if err != nil {
		return d, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT name, mcp FROM project WHERE mcp != '' ORDER BY name`)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var p ProjectMCP
		if err := rows.Scan(&p.Name, &p.Set); err != nil {
			return d, err
		}
		d.Projects = append(d.Projects, p)
	}
	return d, rows.Err()
}

// SetMCPDefault stores set for project, or for the fleet when project is empty, and returns what it replaced; an empty set clears it.
func (s *Store) SetMCPDefault(ctx context.Context, project, set string) (string, error) {
	if set != "" && !ValidMCPDefault(set) {
		return "", fmt.Errorf("%w: mcp default %q must be a set name (%s) or %s", ErrInvalid, set, projectName, MCPNone)
	}
	var old string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		table, kind, key, detail := "fleet", "fleet.mcp_set", "", ""
		query, args := `SELECT mcp FROM fleet`, []any(nil)
		if project != "" {
			table, kind, key, detail = "project", "project.mcp_set", " WHERE name = ?", project+" "
			query, args = `SELECT mcp FROM project`+key, []any{project}
		}
		switch err := tx.QueryRow(query, args...).Scan(&old); {
		case errors.Is(err, sql.ErrNoRows) && project == "":
			return errNoFleet
		case errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("%w: project %s", ErrNotFound, project)
		case err != nil:
			return err
		}
		if old == set {
			return nil
		}
		if _, err := tx.Exec(`UPDATE `+table+` SET mcp = ?`+key, append([]any{set}, args...)...); err != nil {
			return err
		}
		return emit(tx, s.stamp(), kind, 0, detail+dash(old)+" "+dash(set))
	})
	return old, err
}

func dash(set string) string {
	if set == "" {
		return "-"
	}
	return set
}
