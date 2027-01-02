package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var projectName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

var deviceNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
	"com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
	"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// ValidProjectName is the one project-name rule: the regex and not a Windows device.
func ValidProjectName(name string) bool {
	return projectName.MatchString(name) && !deviceNames[name]
}

type Project struct {
	Name      string
	Repo      string
	Settings  string
	CreatedAt string
	Retired   string
}

func (s *Store) AddProject(ctx context.Context, name, repo, settings string) (Project, error) {
	if !ValidProjectName(name) {
		return Project{}, fmt.Errorf("%w: project name %q must match %s and not name a Windows device", ErrInvalid, name, projectName)
	}
	if !filepath.IsAbs(repo) {
		return Project{}, fmt.Errorf("%w: repo %q must be an absolute path", ErrInvalid, repo)
	}
	p := Project{Name: name, Repo: filepath.Clean(repo), Settings: settings, CreatedAt: s.stamp()}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO project(name, repo, settings, created_at) VALUES (?, ?, ?, ?)`, p.Name, s.stored(p.Repo), p.Settings, p.CreatedAt); err != nil {
			if isUnique(err) {
				var retired string
				if tx.QueryRow(`SELECT retired_at FROM project WHERE name = ?`, p.Name).Scan(&retired) == nil && retired != "" {
					return fmt.Errorf("%w: project %s already exists, off the list; run `hand project restore %s` to bring it back", ErrConflict, name, name)
				}
				return fmt.Errorf("%w: project %s already exists", ErrConflict, name)
			}
			return err
		}
		return emit(tx, p.CreatedAt, "project.added", 0, name)
	})
	return p, err
}

// Projects leaves out the projects that are off the list; AllProjects has them too.
func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	all, err := s.AllProjects(ctx)
	return slices.DeleteFunc(all, func(p Project) bool { return p.Retired != "" }), err
}

func (s *Store) AllProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, s.readCompat(`SELECT name, repo, settings, created_at, retired_at FROM project ORDER BY name`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.Name, &p.Repo, &p.Settings, &p.CreatedAt, &p.Retired); err != nil {
			return nil, err
		}
		p.Repo = s.resolved(p.Repo)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) Project(ctx context.Context, name string) (Project, error) {
	var p Project
	err := s.db.QueryRowContext(ctx, s.readCompat(`SELECT name, repo, settings, created_at, retired_at FROM project WHERE name = ?`), name).Scan(&p.Name, &p.Repo, &p.Settings, &p.CreatedAt, &p.Retired)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, fmt.Errorf("%w: project %s", ErrNotFound, name)
	}
	p.Repo = s.resolved(p.Repo)
	return p, err
}

func (s *Store) AdoptProject(ctx context.Context, name, settings string) (string, error) {
	var recorded string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT settings FROM project WHERE name = ?`, name).Scan(&recorded)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: project %s", ErrNotFound, name)
		}
		if err != nil || recorded != "" {
			return err
		}
		recorded = settings
		if _, err := tx.Exec(`UPDATE project SET settings = ? WHERE name = ?`, settings, name); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "project.adopted", 0, name)
	})
	return recorded, err
}

func (s *Store) TrustProject(ctx context.Context, name, settings string) error {
	if settings == "" {
		return fmt.Errorf("%w: settings of project %s are empty", ErrInvalid, name)
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE project SET settings = ? WHERE name = ?`, settings, name)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: project %s", ErrNotFound, name)
		}
		return emit(tx, s.stamp(), "project.trusted", 0, name)
	})
}

func (s *Store) stored(repo string) string { return storedPath(s.home, repo) }

func storedPath(home, repo string) string {
	real := repo
	if r, err := filepath.EvalSymlinks(repo); err == nil {
		real = r
	}
	rel, err := filepath.Rel(home, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return repo
	}
	return rel
}

func (s *Store) resolved(repo string) string {
	if filepath.IsAbs(repo) {
		return repo
	}
	return filepath.Join(s.home, repo)
}

func (s *Store) RebaseProjects(ctx context.Context, from string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT name, repo FROM project ORDER BY name`)
		if err != nil {
			return err
		}
		moved := map[string]string{}
		for rows.Next() {
			var name, repo string
			if err := rows.Scan(&name, &repo); err != nil {
				_ = rows.Close()
				return err
			}
			rel, err := filepath.Rel(from, repo)
			if filepath.IsAbs(repo) && err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				moved[name] = rel
			}
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		at := s.stamp()
		for _, name := range slices.Sorted(maps.Keys(moved)) {
			if _, err := tx.Exec(`UPDATE project SET repo = ? WHERE name = ?`, moved[name], name); err != nil {
				return err
			}
			if err := emit(tx, at, "project.rebased", 0, name); err != nil {
				return err
			}
		}
		return nil
	})
}
