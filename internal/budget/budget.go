package budget

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

const (
	File    = "budget.json"
	Harness = "claude"
)

type Entry struct {
	Harness, Account string
	Daily            float64
}

func Path(getenv func(string) string) (string, error) {
	root, err := fleet.LookupRoot(getenv)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, File), nil
}

func Load(getenv func(string) string) ([]Entry, error) {
	path, err := Path(getenv)
	if err != nil {
		return nil, nil
	}
	return load(path)
}

func load(path string) ([]Entry, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := parse(b)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", state.ErrInvalid, path, err)
	}
	return entries, nil
}

func Find(entries []Entry, harness, account string) (Entry, bool) {
	i := slices.IndexFunc(entries, func(e Entry) bool { return e.Harness == harness && e.Account == named(account) })
	if i < 0 {
		return Entry{}, false
	}
	return entries[i], true
}

func named(account string) string {
	if account == "" {
		return state.DefaultAccount
	}
	return account
}

func validName(account string) bool {
	return account == state.DefaultAccount || state.ValidProjectName(account)
}

func validDaily(daily float64) bool { return daily > 0 && daily <= 100 }

func parse(b []byte) ([]Entry, error) {
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	if !json.Valid(b) {
		return nil, errors.New("not JSON")
	}
	shape := errors.New(`want {"claude":{"NAME":PERCENT}}`)
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, _ := dec.Token(); t != json.Delim('{') {
		return nil, shape
	}
	var entries []Entry
	for dec.More() {
		t, _ := dec.Token()
		harness, _ := t.(string)
		if harness != Harness {
			return nil, fmt.Errorf("%q is not claude: only claude accounts take a share", harness)
		}
		if t, _ := dec.Token(); t != json.Delim('{') {
			return nil, shape
		}
		for dec.More() {
			t, _ := dec.Token()
			name, _ := t.(string)
			var value any
			if err := dec.Decode(&value); err != nil {
				return nil, fmt.Errorf("%s %q wants a number above 0 and at most 100", harness, name)
			}
			daily, number := value.(float64)
			if _, twice := Find(entries, harness, name); twice {
				return nil, fmt.Errorf("%s %s is listed twice", harness, name)
			}
			switch {
			case !validName(name):
				return nil, fmt.Errorf("%q cannot name an account: use default, or the name of an account of accounts.json", name)
			case !number || !validDaily(daily):
				return nil, fmt.Errorf("%s %s wants a number above 0 and at most 100: delete the entry to set no share", harness, name)
			}
			entries = append(entries, Entry{harness, name, daily})
		}
		_, _ = dec.Token()
	}
	return entries, nil
}

func Set(getenv func(string) string, harnessName, account string, daily float64) error {
	account = named(account)
	if err := takesShare(harnessName); err != nil {
		return err
	}
	if !validDaily(daily) {
		return fmt.Errorf("%w: the share of a workday is a number above 0 and at most 100", state.ErrInvalid)
	}
	if err := listed(getenv, harnessName, account); err != nil {
		return err
	}
	return update(getenv, func(entries []Entry) []Entry {
		if i := slices.IndexFunc(entries, func(e Entry) bool { return e.Account == account }); i >= 0 {
			entries[i].Daily = daily
			return entries
		}
		return append(entries, Entry{harnessName, account, daily})
	})
}

func takesShare(harnessName string) error {
	if harnessName != Harness {
		return fmt.Errorf("%w: %q takes no share: only claude accounts do", state.ErrInvalid, harnessName)
	}
	return nil
}

func listed(getenv func(string) string, harnessName, account string) error {
	if account == state.DefaultAccount {
		return nil
	}
	accounts, err := harness.LoadAccounts(getenv)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(accounts, func(a harness.Account) bool { return a.Harness == harnessName && a.Name == account }) {
		return fmt.Errorf("%w: accounts.json has no %s account %q", state.ErrNotFound, harnessName, account)
	}
	return nil
}

func SetSpare(ctx context.Context, getenv func(string) string, st *state.Store, harnessName, account string) (old string, err error) {
	if harnessName != Harness {
		return "", fmt.Errorf("%w: %q takes no spare account: only claude does", state.ErrInvalid, harnessName)
	}
	if account != "" {
		if err := listed(getenv, harnessName, account); err != nil {
			return "", err
		}
	}
	return st.SetAccountSpare(ctx, harnessName, account)
}

func Remove(getenv func(string) string, harnessName, account string) error {
	if err := takesShare(harnessName); err != nil {
		return err
	}
	return update(getenv, func(entries []Entry) []Entry {
		return slices.DeleteFunc(entries, func(e Entry) bool { return e.Harness == harnessName && e.Account == named(account) })
	})
}

func update(getenv func(string) string, change func([]Entry) []Entry) error {
	path, err := Path(getenv)
	if err != nil {
		return err
	}
	unlock, err := locked(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := load(path)
	if err != nil {
		return err
	}
	shares := map[string]float64{}
	for _, e := range change(entries) {
		shares[e.Account] = e.Daily
	}
	b, err := json.MarshalIndent(map[string]map[string]float64{Harness: shares}, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, 0o600, func(w io.Writer) error {
		_, err := w.Write(append(b, '\n'))
		return err
	})
}

func locked(root string) (unlock func(), err error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(root, File+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := flock.Lock(lock, true); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return func() { _ = flock.Release(lock) }, nil
}

func Percent(x float64) int { return int(math.Floor(x + 1e-6)) }

func percent(x float64) string { return strconv.Itoa(Percent(x)) }
