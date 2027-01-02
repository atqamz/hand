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
	rows, err := s.db.QueryContext(ctx, `SELECT f.mcp, p.name, p.mcp FROM fleet f LEFT JOIN project p ON p.mcp != '' AND p.retired_at = '' ORDER BY p.name`)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	seen := false
	for rows.Next() {
		var name, set sql.NullString
		if err := rows.Scan(&d.Fleet, &name, &set); err != nil {
			return d, err
		}
		seen = true
		if name.Valid {
			d.Projects = append(d.Projects, ProjectMCP{Name: name.String, Set: set.String})
		}
	}
	if err := rows.Err(); err != nil {
		return d, err
	}
	if !seen {
		return d, ErrNoFleet
	}
	return d, nil
}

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
			return ErrNoFleet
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
