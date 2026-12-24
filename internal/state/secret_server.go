package state

import (
	"context"
	"database/sql"
	"slices"
	"unicode/utf8"
)

func (s *Store) ServerUses(ctx context.Context, entry string) ([]SecretUse, error) {
	var out []SecretUse
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = serverCards(tx, entry)
		return err
	})
	return out, err
}

func serverCards(tx *sql.Tx, entry string) ([]SecretUse, error) {
	return queryUses(tx, `kind = ? AND decision_id IS NOT NULL AND checked != '' AND checked ->> '$.entry' = ?`, UseServer, entry)
}

func (s *Store) RequestServerUse(ctx context.Context, u SecretUse, matched []int64, q SecretRequest) (SecretUse, error) {
	asked := u
	err := s.tx(ctx, func(tx *sql.Tx) error {
		u = asked
		now := s.stamp()
		u.Kind, u.AskedAt, u.State = UseServer, now, UseRefused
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
			if reason != "" && reason != "needs-answer" {
				u.Reason = reason
			}
		}
		if u.Reason == "" {
			cards, err := serverCards(tx, u.Checked.Entry)
			if err != nil {
				return err
			}
			var open *SecretUse
			for _, p := range cards {
				same := p.SearchPath == u.SearchPath && slices.Equal(p.Checked.Files, u.Checked.Files)
				if !slices.Equal(p.Secrets, u.Secrets) || !same && !slices.Contains(matched, p.ID) {
					continue
				}
				if p.Answer == GrantAllow {
					u = p
					return nil
				}
				if p.State == UseWaiting {
					open = &p
				}
			}
			switch {
			case open != nil:
				u = *open
				return nil
			case q.Unchecked != nil:
				return q.Unchecked
			case utf8.RuneCountInString(q.Card(u)) > MaxQuestion-32:
				u.Reason = "too-long"
			default:
				u.State, u.Reason = UseWaiting, ""
			}
		}
		if u.State != UseWaiting {
			u.EndedAt = now
		}
		if q.DryRun {
			return nil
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
		return SecretUse{}, err
	}
	return u, nil
}

func (s *Store) StartServerUse(ctx context.Context, u SecretUse, matched []int64, q SecretRequest) (SecretUse, []string, error) {
	var values []string
	asked := u
	err := s.tx(ctx, func(tx *sql.Tx) error {
		u, values = asked, nil
		now := s.stamp()
		u.Kind, u.AskedAt, u.EndedAt, u.State = UseServer, now, now, UseRefused
		if u.Reason == "" {
			got, _, reason, err := grantSecrets(tx, u.Secrets, q.Open)
			if err != nil {
				return err
			}
			u.Reason = reason
			if reason == "" || reason == "needs-answer" {
				u.Reason = "needs-answer"
				cards, err := serverCards(tx, u.Checked.Entry)
				if err != nil {
					return err
				}
				if slices.ContainsFunc(cards, func(p SecretUse) bool {
					return p.Answer == GrantAllow && slices.Contains(matched, p.ID) && slices.Equal(p.Secrets, u.Secrets)
				}) {
					u.State, u.Answer, u.StartedAt, u.Reason, values = UseFinished, GrantAllow, now, "started", got
				}
			}
		}
		if err := insertUse(tx, &u); err != nil {
			return err
		}
		if u.State == UseFinished {
			return emitUse(tx, now, "secret.started", u, "")
		}
		return emitUse(tx, now, "secret.refused", u, u.Reason)
	})
	if err != nil {
		return SecretUse{}, nil, err
	}
	return u, values, nil
}
