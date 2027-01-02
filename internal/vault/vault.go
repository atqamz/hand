package vault

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/redact"
	"github.com/atqamz/hand/internal/secret"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

const (
	MaxValue = 32 << 10
	MaxLine  = 200
)

const (
	StateSet        = "set"
	StateNotSet     = "not set"
	StateUnreadable = "unreadable"
)

var (
	ErrName  = fmt.Errorf("%w: a secret's name is 1 to 64 of a-z, 0-9 and -, and never a value", state.ErrInvalid)
	ErrNote  = fmt.Errorf("%w: a note is one line of at most %d characters and never a value", state.ErrInvalid, MaxLine)
	ErrValue = fmt.Errorf("%w: a value is 1 to %d bytes of UTF-8 text without NUL; nothing was stored", state.ErrInvalid, MaxValue)
)

type Vault struct {
	Fleet  string
	Key    secret.Key
	KeyErr error
	st     *state.Store
	root   string
}

func On(ctx context.Context, st *state.Store, root string) (Vault, error) {
	f, err := st.Fleet(ctx)
	if err != nil {
		return Vault{}, err
	}
	v := Vault{st: st, root: root, Fleet: f.ID}
	if root == "" {
		v.KeyErr = errors.New("no folder holds the key file")
		return v, nil
	}
	v.Key, v.KeyErr = secret.Load(root)
	return v, nil
}

func (v *Vault) Unseal(kind, name string, sealed []byte) (string, error) {
	if v.KeyErr != nil {
		return "", v.KeyErr
	}
	plain, err := v.Key.Open(sealed, v.Fleet, kind, name)
	return string(plain), err
}

func (v *Vault) Open(name string, sealed []byte) (string, error) {
	return v.Unseal("value", name, sealed)
}

func (v *Vault) Values(ctx context.Context) ([]string, error) {
	secrets, err := v.st.Secrets(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range secrets {
		if s.Value == nil {
			continue
		}
		if value, err := v.Open(s.Name, s.Value); err == nil {
			out = append(out, value)
		}
	}
	return out, nil
}

func (v *Vault) State(s state.Secret) (string, error) {
	if s.Value == nil {
		return StateNotSet, nil
	}
	if _, err := v.Open(s.Name, s.Value); err != nil {
		return StateUnreadable, err
	}
	return StateSet, nil
}

func (v *Vault) Set(ctx context.Context, name string, note *string, read func() (string, error), had ...bool) error {
	return v.set(ctx, name, note, read, func(sealed []byte) error { return v.st.SetSecret(ctx, name, sealed, note, had...) })
}

func (v *Vault) SetAsked(ctx context.Context, decision int64, name string, read func() (string, error)) error {
	return v.set(ctx, name, nil, read, func(sealed []byte) error { return v.st.SetAskedSecret(ctx, decision, name, sealed) })
}

func (v *Vault) set(ctx context.Context, name string, note *string, read func() (string, error), store func([]byte) error) error {
	if !state.ValidProjectName(name) {
		return ErrName
	}
	secrets, err := v.st.Secrets(ctx)
	if err != nil {
		return err
	}
	valuesExist := slices.ContainsFunc(secrets, func(s state.Secret) bool { return s.Value != nil })
	if errors.Is(v.KeyErr, secret.ErrNoKey) {
		v.Key, v.KeyErr = secret.Create(v.root, valuesExist)
	}
	if v.KeyErr != nil {
		return fmt.Errorf("%w: %w", state.ErrConflict, v.KeyErr)
	}
	others, err := v.Values(ctx)
	if err != nil {
		return err
	}
	if Literal(name, others) {
		return ErrName
	}
	value, err := read()
	if err != nil {
		return err
	}
	if Literal(name, []string{value}) {
		return ErrName
	}
	kept := ""
	if note != nil {
		kept = *note
	} else if i := slices.IndexFunc(secrets, func(s state.Secret) bool { return s.Name == name }); i >= 0 {
		kept = secrets[i].Note
	}
	if !OneShortLine(kept) || Literal(kept, append(others, value)) {
		return ErrNote
	}
	sealed, err := v.Key.Seal([]byte(value), v.Fleet, "value", name)
	if err != nil {
		return err
	}
	return store(sealed)
}

func (v *Vault) Output(ctx context.Context, id int64) (string, error) {
	u, err := v.st.SecretUse(ctx, id)
	if err != nil {
		return "", err
	}
	ref := state.SecretUseRef(id)
	if u.Output == nil {
		return "", fmt.Errorf("%w: no output is kept for %s: it is kept only for a finished run of a task, until the task closes", state.ErrNotFound, ref)
	}
	out, err := v.Unseal("output", ref, u.Output)
	if err != nil {
		return "", fmt.Errorf("%w: %w", state.ErrConflict, err)
	}
	return strings.ToValidUTF8(out, "?"), nil
}

func Value(data []byte) (string, error) {
	if n := len(data); n > 0 && data[n-1] == '\n' {
		data = data[:n-1]
		if n > 1 && data[n-2] == '\r' {
			data = data[:n-2]
		}
	}
	if len(data) == 0 || len(data) > MaxValue || !utf8.Valid(data) || slices.Contains(data, 0) {
		return "", ErrValue
	}
	return string(data), nil
}

func Holds(text string, values []string) bool {
	return secret.Contains(text, values) || slices.Contains(values, text)
}

func Literal(text string, values []string) bool {
	return redact.Text(text) != text || Holds(text, values)
}

func Hide(text string, values []string) string {
	text = redact.Split(secret.Mask(text, values), func(joined string, _ []int) [][]int {
		var out [][]int
		for _, v := range values {
			v = strings.Join(strings.Fields(v), " ")
			if len(v) < 8 {
				continue
			}
			for from := 0; ; {
				i := strings.Index(joined[from:], v)
				if i < 0 {
					break
				}
				out = append(out, []int{from + i, from + i + len(v), from + i})
				from += i + len(v)
			}
		}
		return out
	})
	return redact.Lines(text)
}

func (v *Vault) EveryValue(ctx context.Context) ([]string, error) {
	secrets, err := v.st.Secrets(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range secrets {
		if s.Value == nil {
			continue
		}
		value, err := v.Open(s.Name, s.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, nil
}

func Unprintable(c rune) bool { return !unicode.IsPrint(c) }

func OneShortLine(s string) bool {
	return utf8.RuneCountInString(s) <= MaxLine && !strings.ContainsFunc(s, Unprintable)
}

func ShownCommand(argv []string) string {
	out := make([]string, len(argv))
	for i, a := range argv {
		switch {
		case strings.ContainsFunc(a, Unprintable):
			a = strconv.Quote(a)
		case a == "" || strings.ContainsAny(a, " '\"\\$`;&|<>()*?"):
			a = toon.ShellQuote(a)
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

func LockPath(home string, id int64) string {
	return filepath.Join(home, "locks", "secret-"+state.SecretUseRef(id)+".lock")
}

func LoseUses(ctx context.Context, st *state.Store, home string) error {
	return st.LoseSecretUses(ctx, func(id int64) (bool, error) { return flock.Held(LockPath(home, id)) })
}

func Uses(ctx context.Context, st *state.Store, home, name string) ([]state.SecretUse, error) {
	if err := LoseUses(ctx, st, home); err != nil {
		return nil, err
	}
	return st.SecretUses(ctx, name)
}
