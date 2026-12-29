package state

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/secret"
)

const (
	SecretAsk    = "ask"
	SecretAlways = "always"
	SecretNever  = "never"
)

var SecretPermissions = []string{SecretAsk, SecretAlways, SecretNever}

const (
	UseWaiting   = "waiting"
	UseRefused   = "refused"
	UseRunning   = "running"
	UseChanged   = "changed"
	UseFinished  = "finished"
	UseCancelled = "cancelled"
	UseUnknown   = "unknown"
)

const (
	UseRun    = "run"
	UseAsk    = "ask"
	UseServer = "server"
)

const (
	GrantOnce   = "once"
	GrantTask   = "task"
	GrantAlways = SecretAlways
	GrantNotNow = "not-now"
	GrantNever  = SecretNever
	GrantAllow  = "allow"
)

type SecretChoice struct{ Key, Grant, Label string }

var SecretChoices = []SecretChoice{
	{"1", GrantOnce, "Only this time"},
	{"2", GrantTask, "For this task"},
	{"3", GrantAlways, "Always for this secret"},
	{"4", GrantNotNow, "Not now"},
	{"5", GrantNever, "Never for this secret"},
}

var ServerChoices = []SecretChoice{
	{"1", GrantAllow, "Allow this server"},
	{"2", GrantNotNow, "Not now"},
	{"3", GrantNever, "Never for this secret"},
}

func OfferedChoices(u SecretUse) []SecretChoice {
	choices := SecretChoices
	if u.Kind == UseServer {
		choices = ServerChoices
	}
	return slices.DeleteFunc(slices.Clone(choices), func(c SecretChoice) bool {
		return (c.Grant == GrantAlways || c.Grant == GrantNever) && len(u.Checked.Asked) != 1
	})
}

func ChosenGrant(u SecretUse, answer string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(answer), "\n")
	line = strings.TrimSpace(line)
	if u.Kind == UseAsk {
		return GrantNotNow
	}
	for _, c := range OfferedChoices(u) {
		full := c.Key + ". " + c.Label
		for _, form := range []string{c.Key, c.Key + ".", c.Key + ")", c.Label, full} {
			if strings.EqualFold(line, form) {
				return c.Grant
			}
		}
		if strings.HasPrefix(line, full+" — ") {
			return c.Grant
		}
	}
	return GrantNotNow
}

type SecretChecked struct {
	Files  []secret.File `json:"files,omitempty"`
	Values []string      `json:"values,omitempty"`
	Asked  []string      `json:"asked,omitempty"`
	Entry  string        `json:"entry,omitempty"`
}

func SecretUseRef(id int64) string { return "u" + strconv.FormatInt(id, 10) }

type Secret struct {
	Name       string
	Note       string
	Permission string
	Value      []byte
	LastUsed   string
}

type SecretRef struct {
	Env  string `json:"env"`
	Name string `json:"name"`
}

type SecretUse struct {
	ID         int64
	Kind       string
	TaskID     int64
	AttemptID  int64
	DecisionID int64
	Who        string
	Secrets    []SecretRef
	Command    []string
	Folder     string
	SearchPath string
	Checked    SecretChecked
	Purpose    string
	Place      string
	Answer     string
	State      string
	Reason     string
	ExitCode   *int
	Output     []byte
	AskedAt    string
	StartedAt  string
	EndedAt    string
}

const secretColumns = `name, note, permission, value,
	COALESCE((SELECT u.started_at FROM secret_use u, json_each(u.secrets) j WHERE j.value ->> '$.name' = secret.name AND u.started_at != '' ORDER BY u.id DESC LIMIT 1), '')`

func scanSecret(row interface{ Scan(...any) error }) (Secret, error) {
	var s Secret
	err := row.Scan(&s.Name, &s.Note, &s.Permission, &s.Value, &s.LastUsed)
	return s, err
}

func (s *Store) Secrets(ctx context.Context) ([]Secret, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+secretColumns+` FROM secret ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Secret
	for rows.Next() {
		sec, err := scanSecret(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sec)
	}
	return out, rows.Err()
}

var errNoSecret = fmt.Errorf("%w: no secret of that name; `hand secret list` shows the names", ErrNotFound)

func (s *Store) RunnerCache(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM cache`).Scan(&n)
	return n > 0, err
}

func (s *Store) SetSecret(ctx context.Context, name string, sealed []byte, note *string, want ...bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return setSecret(tx, s.stamp(), name, sealed, note, want...) })
}

func (s *Store) SetAskedSecret(ctx context.Context, decision int64, name string, sealed []byte) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var open int
		if err := tx.QueryRow(`SELECT count(*) FROM decision WHERE id = ? AND status = ?`, decision, DecisionOpen).Scan(&open); err != nil {
			return err
		}
		if open == 0 {
			return ErrNotAsking(decision)
		}
		return setSecret(tx, s.stamp(), name, sealed, nil)
	})
}

func ErrNotAsking(decision int64) error {
	return fmt.Errorf("%w: decision %s is not waiting for a value", ErrConflict, DecisionRef(decision))
}

func setSecret(tx *sql.Tx, now, name string, sealed []byte, note *string, want ...bool) error {
	kind := "secret.added"
	var had int
	if err := tx.QueryRow(`SELECT count(*) FROM secret WHERE name = ?`, name).Scan(&had); err != nil {
		return err
	}
	if had > 0 {
		kind = "secret.value"
	}
	if len(want) > 0 && want[0] != (had > 0) {
		if had > 0 {
			return fmt.Errorf("%w: a secret named %s exists already", ErrConflict, name)
		}
		return errNoSecret
	}
	if _, err := tx.Exec(`INSERT INTO secret(name, note, value, created_at, updated_at) VALUES (?, COALESCE(?, ''), ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET note = COALESCE(?, note), value = excluded.value, updated_at = excluded.updated_at`,
		name, note, sealed, now, now, note); err != nil {
		return err
	}
	if err := emit(tx, now, kind, 0, name); err != nil {
		return err
	}
	return answerSecretAsks(tx, name, now)
}

func answerSecretAsks(tx *sql.Tx, name, now string) error {
	asks, err := queryUses(tx, `kind = ? AND state = ? AND secrets -> 0 ->> '$.name' = ?`, UseAsk, UseWaiting, name)
	if err != nil {
		return err
	}
	for _, u := range asks {
		if _, err := tx.Exec(`UPDATE secret_use SET state = ?, reason = '', answer = 'added', answered_at = ?, ended_at = ? WHERE id = ?`, UseFinished, now, now, u.ID); err != nil {
			return err
		}
		if err := emit(tx, now, "secret.answered", u.TaskID, SecretUseRef(u.ID)+" added "+name); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE decision SET status = ?, answer = ?, answered_by = 'operator', closed_at = ? WHERE id = ? AND status = ?`,
			DecisionAnswered, name+" now has a value.", now, u.DecisionID, DecisionOpen)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return cmpErr(err, fmt.Errorf("%w: decision %s changed concurrently", ErrConflict, DecisionRef(u.DecisionID)))
		}
		if err := emit(tx, now, "decision."+DecisionAnswered, u.TaskID, DecisionRef(u.DecisionID)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) AllowSecret(ctx context.Context, name, permission string) error {
	if !slices.Contains(SecretPermissions, permission) {
		return fmt.Errorf("%w: a secret is at %s", ErrInvalid, strings.Join(SecretPermissions, ", "))
	}
	return s.tx(ctx, func(tx *sql.Tx) error { return allowSecret(tx, name, permission, s.stamp()) })
}

func allowSecret(tx *sql.Tx, name, permission, now string) error {
	res, err := tx.Exec(`UPDATE secret SET permission = ?, updated_at = ? WHERE name = ?`, permission, now, name)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmpErr(err, errNoSecret)
	}
	return emit(tx, now, "secret.permission", 0, name+" "+permission)
}

func (s *Store) RemoveSecret(ctx context.Context, name string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM secret WHERE name = ?`, name)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmpErr(err, errNoSecret)
		}
		return emit(tx, s.stamp(), "secret.removed", 0, name)
	})
}

func cmpErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

type SecretRequest struct {
	Open      func(name string, sealed []byte) (string, error)
	Hold      func(id int64) error
	Card      func(SecretUse) string
	Unchecked error
	DryRun    bool
}

func (s *Store) RequestSecretUse(ctx context.Context, u SecretUse, q SecretRequest) (SecretUse, []string, error) {
	var values []string
	asked := u
	err := s.tx(ctx, func(tx *sql.Tx) error {
		u, values = asked, nil
		now := s.stamp()
		u.Kind, u.AskedAt, u.State = UseRun, now, UseRefused
		if u.Reason == "" {
			closed, err := taskClosed(tx, u.TaskID)
			if err != nil {
				return err
			}
			if closed {
				u.State, u.Reason = UseCancelled, "task-closed"
			}
		}
		if u.Reason == "" {
			var err error
			if values, u.Checked.Asked, u.Reason, err = grantSecrets(tx, u.Secrets, q.Open); err != nil {
				return err
			}
		}
		if u.TaskID != 0 && (u.Reason == "" || u.Reason == "needs-answer") {
			var err error
			if u.Checked.Values, err = secretMarks(tx, u.Secrets); err != nil {
				return err
			}
			prior, found, err := sameUse(tx, u, `state = 'waiting' AND (answer != '' OR ?)`, u.Reason != "")
			if err != nil {
				return err
			}
			if found {
				u, values = prior, nil
				return nil
			}
			if u.Reason != "" {
				if _, found, err = sameUse(tx, u, `answer = ?`, GrantTask); err != nil {
					return err
				}
				if found {
					u.Answer, u.Reason = GrantTask, ""
				} else if q.Unchecked != nil {
					return q.Unchecked
				} else if utf8.RuneCountInString(q.Card(u)) > MaxQuestion-32 {
					u.Reason = "too-long"
				} else {
					u.State = UseWaiting
				}
			}
		}
		switch {
		case u.Reason == "":
			u.State, u.Answer, u.StartedAt = UseRunning, cmp.Or(u.Answer, GrantAlways), now
		case u.State != UseWaiting:
			u.EndedAt = now
		}
		if q.DryRun {
			return nil
		}
		if err := insertUse(tx, &u); err != nil {
			return err
		}
		switch u.State {
		case UseRunning:
			if err := q.Hold(u.ID); err != nil {
				return err
			}
			return emitUse(tx, now, "secret.started", u, "")
		case UseWaiting:
			return s.addSecretCard(tx, &u, q.Card)
		}
		return emitUse(tx, now, "secret."+u.State, u, u.Reason)
	})
	if err != nil {
		return SecretUse{}, nil, err
	}
	return u, values, nil
}

func (s *Store) RequestSecretAsk(ctx context.Context, u SecretUse, q SecretRequest) (SecretUse, bool, error) {
	works := false
	asked := u
	err := s.tx(ctx, func(tx *sql.Tx) error {
		u, works = asked, false
		now := s.stamp()
		u.Kind, u.AskedAt, u.State = UseAsk, now, UseRefused
		if u.Reason == "" {
			closed, err := taskClosed(tx, u.TaskID)
			if err != nil {
				return err
			}
			if closed {
				u.State, u.Reason = UseCancelled, "task-closed"
			}
		}
		if u.Reason == "" {
			_, _, reason, err := grantSecrets(tx, u.Secrets, q.Open)
			if err != nil {
				return err
			}
			switch reason {
			case "", "needs-answer":
				works = true
				return nil
			case "never":
				u.Reason = reason
			default:
				open, err := queryUses(tx, `kind = ? AND state = ? AND task_id = ? AND secrets -> 0 ->> '$.name' = ?`, UseAsk, UseWaiting, u.TaskID, u.Secrets[0].Name)
				if err != nil {
					return err
				}
				if len(open) > 0 {
					u = open[0]
					return nil
				}
				u.State, u.Reason = UseWaiting, "needs-answer"
			}
		}
		if u.State != UseWaiting {
			u.EndedAt = now
		}
		if err := insertUse(tx, &u); err != nil {
			return err
		}
		if u.State == UseWaiting {
			return s.addSecretCard(tx, &u, q.Card)
		}
		return emitUse(tx, now, "secret."+u.State, u, u.Reason)
	})
	if err != nil {
		return SecretUse{}, false, err
	}
	return u, works, nil
}

func insertUse(tx *sql.Tx, u *SecretUse) error {
	secrets, err := json.Marshal(append([]SecretRef{}, u.Secrets...))
	if err != nil {
		return err
	}
	command, err := json.Marshal(append([]string{}, u.Command...))
	if err != nil {
		return err
	}
	checked, err := json.Marshal(u.Checked)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO secret_use(kind, task_id, attempt_id, who, secrets, command, folder, search_path, checked, purpose, place, answer, state, reason, asked_at, started_at, ended_at)
		VALUES (?, NULLIF(?, 0), NULLIF(?, 0), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.Kind, u.TaskID, u.AttemptID, u.Who, string(secrets), string(command), u.Folder, u.SearchPath, string(checked), u.Purpose, u.Place, u.Answer, u.State, u.Reason, u.AskedAt, u.StartedAt, u.EndedAt)
	if err != nil {
		return err
	}
	u.ID, err = res.LastInsertId()
	return err
}

func (s *Store) addSecretCard(tx *sql.Tx, u *SecretUse, card func(SecretUse) string) error {
	d := Decision{TaskID: u.TaskID, Question: card(*u), Status: DecisionOpen, CreatedAt: u.AskedAt}
	if err := insertDecision(tx, &d); err != nil {
		return err
	}
	u.DecisionID = d.ID
	if _, err := tx.Exec(`UPDATE secret_use SET decision_id = ? WHERE id = ?`, d.ID, u.ID); err != nil {
		return err
	}
	return emitUse(tx, u.AskedAt, "secret.waiting", *u, DecisionRef(d.ID))
}

func emitUse(tx *sql.Tx, now, kind string, u SecretUse, extra string) error {
	detail := SecretUseRef(u.ID)
	if extra != "" {
		detail += " " + extra
	}
	for _, ref := range u.Secrets {
		detail += " " + ref.Name
	}
	return emit(tx, now, kind, u.TaskID, detail)
}

func sameUse(tx *sql.Tx, u SecretUse, where string, arg any) (SecretUse, bool, error) {
	uses, err := queryUses(tx, `kind = 'run' AND task_id = ? AND `+where, u.TaskID, arg)
	if err != nil {
		return SecretUse{}, false, err
	}
	for _, p := range uses {
		if slices.Equal(p.Secrets, u.Secrets) && slices.Equal(p.Command, u.Command) && p.Folder == u.Folder && p.SearchPath == u.SearchPath &&
			slices.Equal(p.Checked.Files, u.Checked.Files) && slices.Equal(p.Checked.Values, u.Checked.Values) {
			return p, true, nil
		}
	}
	return SecretUse{}, false, nil
}

func secretMarks(tx *sql.Tx, refs []SecretRef) ([]string, error) {
	out := make([]string, len(refs))
	for i, ref := range refs {
		var sealed []byte
		if err := tx.QueryRow(`SELECT value FROM secret WHERE name = ?`, ref.Name).Scan(&sealed); err != nil {
			return nil, err
		}
		sum := sha256.Sum256(sealed)
		out[i] = hex.EncodeToString(sum[:])
	}
	return out, nil
}

func (s *Store) StartSecretUse(ctx context.Context, id, taskID int64, folder string, files []secret.File, q SecretRequest) (SecretUse, []string, error) {
	var u SecretUse
	var values []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		values = nil
		uses, err := queryUses(tx, `id = ? AND kind = 'run'`, id)
		if err != nil || len(uses) == 0 {
			return cmpErr(err, fmt.Errorf("%w: no use %s", ErrNotFound, SecretUseRef(id)))
		}
		if u = uses[0]; u.State != UseWaiting || u.Answer == "" {
			return nil
		}
		if u.TaskID != taskID {
			return fmt.Errorf("%w: use %s is started by a worker of %s", ErrConflict, SecretUseRef(id), TaskRef(u.TaskID))
		}
		var reason string
		if values, _, reason, err = grantSecrets(tx, u.Secrets, q.Open); err != nil {
			return err
		}
		u.State, u.Reason = UseChanged, ""
		switch {
		case reason == "needs-answer" && u.Answer == GrantAlways:
			u.Reason = "secret"
		case reason != "" && reason != "needs-answer":
			u.State, u.Reason = UseRefused, reason
		default:
			marks, err := secretMarks(tx, u.Secrets)
			if err != nil {
				return err
			}
			role := func(all []secret.File, role string) []secret.File {
				return slices.DeleteFunc(slices.Clone(all), func(f secret.File) bool { return f.Role != role })
			}
			switch {
			case !slices.Equal(marks, u.Checked.Values):
				u.Reason = "secret"
			case folder != u.Folder:
				u.Reason = "folder"
			case !slices.Equal(role(files, secret.RoleProgram), role(u.Checked.Files, secret.RoleProgram)):
				u.Reason = "program"
			case !slices.Equal(files, u.Checked.Files):
				u.Reason = "file"
			default:
				u.State = UseRunning
			}
		}
		now := s.stamp()
		if u.State == UseRunning {
			u.StartedAt = now
		} else {
			u.EndedAt = now
		}
		res, err := tx.Exec(`UPDATE secret_use SET state = ?, reason = ?, started_at = ?, ended_at = ? WHERE id = ? AND state = ?`, u.State, u.Reason, u.StartedAt, u.EndedAt, id, UseWaiting)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return cmpErr(err, fmt.Errorf("%w: use %s changed concurrently", ErrConflict, SecretUseRef(id)))
		}
		if u.State != UseRunning {
			values = nil
			return emitUse(tx, now, "secret."+u.State, u, u.Reason)
		}
		if err := q.Hold(id); err != nil {
			return err
		}
		return emitUse(tx, now, "secret.started", u, "")
	})
	if err != nil {
		return SecretUse{}, nil, err
	}
	return u, values, nil
}

func (s *Store) SecretCard(ctx context.Context, decisionID int64) (SecretUse, bool, error) {
	u, err := scanUse(s.db.QueryRowContext(ctx, `SELECT `+useColumns+` FROM secret_use WHERE decision_id = ?`, decisionID))
	if errors.Is(err, sql.ErrNoRows) {
		return SecretUse{}, false, nil
	}
	return u, err == nil, err
}

func (s *Store) AnswerSecret(ctx context.Context, id int64, answer, by, grant string) (Decision, error) {
	return s.closeCard(ctx, id, DecisionAnswered, answer, by, false, false, func(tx *sql.Tx, now string) error {
		uses, err := queryUses(tx, `decision_id = ? AND state = 'waiting'`, id)
		if err != nil || len(uses) == 0 {
			return cmpErr(err, fmt.Errorf("%w: decision %s is not a waiting secret card", ErrConflict, DecisionRef(id)))
		}
		u := uses[0]
		if grant != GrantNotNow && (u.Kind == UseAsk || !slices.ContainsFunc(OfferedChoices(u), func(c SecretChoice) bool { return c.Grant == grant })) {
			return fmt.Errorf("%w: decision %s does not offer %q", ErrInvalid, DecisionRef(id), grant)
		}
		if grant == GrantAlways || grant == GrantNever {
			if err := allowSecret(tx, u.Checked.Asked[0], grant, now); err != nil {
				return err
			}
		}
		u.State, u.Reason, u.EndedAt = UseWaiting, "", ""
		switch grant {
		case GrantNever, GrantNotNow:
			u.State, u.Reason, u.EndedAt = UseRefused, grant, now
		case GrantAllow:
			u.State, u.EndedAt = UseFinished, now
		}
		if _, err := tx.Exec(`UPDATE secret_use SET state = ?, reason = ?, answer = ?, answered_at = ?, ended_at = ? WHERE id = ?`, u.State, u.Reason, grant, now, u.EndedAt, u.ID); err != nil {
			return err
		}
		if u.State == UseRefused {
			return emitUse(tx, now, "secret.refused", u, grant)
		}
		return emitUse(tx, now, "secret.answered", u, grant)
	})
}

func closeSecretUses(tx *sql.Tx, taskID int64, now string) error {
	return closeAll(tx, taskID, now, "secret."+UseCancelled, SecretUseRef, `UPDATE secret_use SET state = ?, reason = 'task-closed', ended_at = ? WHERE task_id = ? AND state = ? RETURNING id`,
		UseCancelled, now, taskID, UseWaiting)
}

func grantSecrets(tx *sql.Tx, refs []SecretRef, open func(string, []byte) (string, error)) ([]string, []string, string, error) {
	rank := []string{"unknown-name", "never", "no-value", "needs-answer"}
	worst := len(rank)
	values := make([]string, len(refs))
	var asked []string
	for i, ref := range refs {
		var permission string
		var sealed []byte
		err := tx.QueryRow(`SELECT permission, value FROM secret WHERE name = ?`, ref.Name).Scan(&permission, &sealed)
		reason := ""
		switch {
		case errors.Is(err, sql.ErrNoRows):
			reason = "unknown-name"
		case err != nil:
			return nil, nil, "", err
		case permission == SecretNever:
			reason = "never"
		default:
			value, err := open(ref.Name, sealed)
			switch {
			case sealed == nil || err != nil:
				reason = "no-value"
			case permission != SecretAlways:
				reason, values[i] = "needs-answer", value
				if !slices.Contains(asked, ref.Name) {
					asked = append(asked, ref.Name)
				}
			default:
				values[i] = value
			}
		}
		if reason != "" {
			worst = min(worst, slices.Index(rank, reason))
		}
	}
	switch {
	case worst == len(rank):
		return values, nil, "", nil
	case rank[worst] == "needs-answer":
		return values, asked, rank[worst], nil
	}
	return nil, nil, rank[worst], nil
}

func taskClosed(tx *sql.Tx, id int64) (bool, error) {
	if id == 0 {
		return false, nil
	}
	var status string
	if err := tx.QueryRow(`SELECT status FROM task WHERE id = ?`, id).Scan(&status); err != nil {
		return false, err
	}
	return status == StatusDone || status == StatusAbandoned, nil
}

func (s *Store) FinishSecretUse(ctx context.Context, id int64, reason string, exit *int, sealed []byte) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var task int64
		if err := tx.QueryRow(`SELECT COALESCE(task_id, 0) FROM secret_use WHERE id = ? AND state = ?`, id, UseRunning).Scan(&task); err != nil {
			return err
		}
		closed, err := taskClosed(tx, task)
		if err != nil {
			return err
		}
		if closed || task == 0 {
			sealed = nil
		}
		now := s.stamp()
		if _, err := tx.Exec(`UPDATE secret_use SET state = ?, reason = ?, exit_code = ?, output = ?, ended_at = ? WHERE id = ?`, UseFinished, reason, exit, sealed, now, id); err != nil {
			return err
		}
		detail := SecretUseRef(id) + " " + reason
		if exit != nil {
			detail += " " + strconv.Itoa(*exit)
		}
		return emit(tx, now, "secret.finished", task, detail)
	})
}

func (s *Store) LoseSecretUses(ctx context.Context, held func(id int64) (bool, error)) error {
	var running int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM secret_use WHERE state = ?`, UseRunning).Scan(&running); err != nil || running == 0 {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, COALESCE(task_id, 0) FROM secret_use WHERE state = ? ORDER BY id`, UseRunning)
		if err != nil {
			return err
		}
		var ids, tasks []int64
		for rows.Next() {
			var id, task int64
			if err := rows.Scan(&id, &task); err != nil {
				rows.Close()
				return err
			}
			ids, tasks = append(ids, id), append(tasks, task)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		now := s.stamp()
		for i, id := range ids {
			if alive, err := held(id); err != nil || alive {
				if err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(`UPDATE secret_use SET state = ?, reason = 'lost', ended_at = ? WHERE id = ?`, UseUnknown, now, id); err != nil {
				return err
			}
			if err := emit(tx, now, "secret.lost", tasks[i], SecretUseRef(id)); err != nil {
				return err
			}
		}
		return nil
	})
}

const useColumns = `id, kind, COALESCE(task_id, 0), COALESCE(attempt_id, 0), COALESCE(decision_id, 0), who, secrets, command, folder, search_path, checked, purpose, place, answer, state, reason, exit_code, output, asked_at, started_at, ended_at`

func scanUse(row interface{ Scan(...any) error }) (SecretUse, error) {
	var u SecretUse
	var secrets, command, checked string
	var exit sql.NullInt64
	if err := row.Scan(&u.ID, &u.Kind, &u.TaskID, &u.AttemptID, &u.DecisionID, &u.Who, &secrets, &command, &u.Folder, &u.SearchPath, &checked, &u.Purpose, &u.Place, &u.Answer, &u.State, &u.Reason, &exit, &u.Output, &u.AskedAt, &u.StartedAt, &u.EndedAt); err != nil {
		return u, err
	}
	if checked != "" {
		if err := json.Unmarshal([]byte(checked), &u.Checked); err != nil {
			return u, err
		}
	}
	if exit.Valid {
		code := int(exit.Int64)
		u.ExitCode = &code
	}
	if err := json.Unmarshal([]byte(secrets), &u.Secrets); err != nil {
		return u, err
	}
	return u, json.Unmarshal([]byte(command), &u.Command)
}

func queryUses(tx *sql.Tx, where string, args ...any) ([]SecretUse, error) {
	rows, err := tx.Query(`SELECT `+useColumns+` FROM secret_use WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecretUse
	for rows.Next() {
		u, err := scanUse(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) SecretUse(ctx context.Context, id int64) (SecretUse, error) {
	u, err := scanUse(s.db.QueryRowContext(ctx, `SELECT `+useColumns+` FROM secret_use WHERE id = ? AND kind = 'run'`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return u, fmt.Errorf("%w: no use %s", ErrNotFound, SecretUseRef(id))
	}
	return u, err
}

func (s *Store) SecretUses(ctx context.Context, name string) ([]SecretUse, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+useColumns+` FROM secret_use WHERE (? = '' OR EXISTS (SELECT 1 FROM json_each(secret_use.secrets) j WHERE j.value ->> '$.name' = ?)) ORDER BY id`, name, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecretUse
	for rows.Next() {
		u, err := scanUse(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func dropSecretOutputs(tx *sql.Tx, taskID int64, now string) error {
	if err := closeAll(tx, taskID, now, "secret.output_removed", SecretUseRef, `SELECT id FROM secret_use WHERE task_id = ? AND output IS NOT NULL`, taskID); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE secret_use SET output = NULL WHERE task_id = ?`, taskID)
	return err
}
