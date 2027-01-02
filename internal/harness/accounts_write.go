package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/state"
)

type accountsEntry struct {
	key   string
	value json.RawMessage
}

func AddAccount(getenv func(string) string, harness, name string) (Account, error) {
	if accountVars[harness] == "" {
		return Account{}, fmt.Errorf("%w: %q is not claude or codex", state.ErrInvalid, harness)
	}
	if name == state.DefaultAccount || !state.ValidProjectName(name) {
		return Account{}, fmt.Errorf("%w: %q cannot name an account: use a-z, 0-9 and -, and not default", state.ErrInvalid, name)
	}
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return Account{}, fmt.Errorf("%w: set HOME to an absolute path", state.ErrInvalid)
	}
	root, err := fleet.LookupRoot(getenv)
	if err != nil {
		return Account{}, err
	}
	a := Account{harness, name, filepath.Join(root, "accounts", harness+"-"+name)}
	if info, err := os.Stat(a.Folder); err == nil && !info.IsDir() {
		return Account{}, fmt.Errorf("%w: %s is not a folder", state.ErrConflict, a.Folder)
	}
	folder, err := json.Marshal(a.Folder)
	if err != nil {
		return Account{}, err
	}
	return a, updateAccounts(getenv, nil, nil, func(listed []Account, top []accountsEntry) ([]accountsEntry, error) {
		for _, l := range listed {
			switch {
			case l.Harness == harness && l.Name == name:
				return nil, fmt.Errorf("%w: %s is listed already", state.ErrConflict, state.AccountLabel(harness, name))
			case SameFolder(l.Folder, a.Folder):
				return nil, fmt.Errorf("%w: %s is the folder of %s already", state.ErrConflict, a.Folder, state.AccountLabel(l.Harness, l.Name))
			}
		}
		for _, h := range []string{"claude", "codex"} {
			used := getenv(accountVars[h])
			if SameFolder(a.Folder, filepath.Join(home, "."+h)) || used != "" && SameFolder(a.Folder, used) {
				return nil, fmt.Errorf("%w: %s is the default login's folder", state.ErrConflict, a.Folder)
			}
		}
		i := slices.IndexFunc(top, func(e accountsEntry) bool { return e.key == harness })
		if i < 0 {
			i, top = len(top), append(top, accountsEntry{harness, json.RawMessage("{}")})
		}
		names, err := accountsEntries(top[i].value)
		if err != nil {
			return nil, err
		}
		if top[i].value, err = joinAccounts(append(names, accountsEntry{name, folder})); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(a.Folder, 0o700); err != nil {
			return nil, err
		}
		_ = os.Chmod(filepath.Dir(a.Folder), 0o700)
		return top, nil
	})
}

func RemoveAccount(getenv func(string) string, harness, name string, before, after func(Account) error) error {
	if err := UnknownAccounts(harness); err != nil {
		return fmt.Errorf("%w: %v", state.ErrNotFound, err)
	}
	var removed Account
	unnamed := func(a Account) error {
		for _, h := range []string{"claude", "codex"} {
			if used := getenv(accountVars[h]); used != "" && SameFolder(a.Folder, used) {
				return fmt.Errorf("%w: %s names the folder of %s, so the folder would become the default login; start the Board without that variable first", state.ErrConflict, accountVars[h], state.AccountLabel(harness, name))
			}
		}
		return after(a)
	}
	return updateAccounts(getenv, &removed, unnamed, func(listed []Account, top []accountsEntry) ([]accountsEntry, error) {
		i := slices.IndexFunc(listed, func(a Account) bool { return a.Harness == harness && a.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("%w: accounts.json has no %s account %q", state.ErrNotFound, harness, name)
		}
		removed = listed[i]
		if err := before(removed); err != nil {
			return nil, err
		}
		for i, e := range top {
			if e.key != harness {
				continue
			}
			names, err := accountsEntries(e.value)
			if err != nil {
				return nil, err
			}
			top[i].value, err = joinAccounts(slices.DeleteFunc(names, func(e accountsEntry) bool { return e.key == name }))
			if err != nil {
				return nil, err
			}
		}
		return top, nil
	})
}

func HoldAccounts(getenv func(string) string) (release func(), err error) {
	path, err := accountsFile(getenv)
	if err != nil {
		return nil, err
	}
	release, err = flock.Hold(path + ".lock")
	if !errors.Is(err, syscall.EROFS) && !errors.Is(err, fs.ErrPermission) {
		return release, err
	}
	lock, rerr := os.Open(path + ".lock")
	if errors.Is(rerr, fs.ErrNotExist) {
		return func() {}, nil
	}
	if rerr != nil {
		return nil, err
	}
	if _, err := flock.Lock(lock, true); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return func() { _ = flock.Release(lock) }, nil
}

func AccountsHeld(getenv func(string) string) bool {
	path, err := accountsFile(getenv)
	if err != nil {
		return false
	}
	held, err := flock.Held(path + ".lock")
	return held && err == nil
}

func HoldSignIn(getenv func(string) string, harness, name string) (a Account, release func(), err error) {
	if a, err = listedAccount(getenv, harness, name); err != nil {
		return Account{}, nil, err
	}
	path, err := signInFile(getenv, a)
	if err != nil {
		return Account{}, nil, err
	}
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if errors.Is(err, syscall.EROFS) || errors.Is(err, fs.ErrPermission) {
		if lock, err = os.Open(path); err != nil {
			return a, func() {}, nil
		}
	}
	if err != nil {
		return Account{}, nil, err
	}
	if err = flock.Share(lock); err == nil {
		a, err = listedAccount(getenv, harness, name)
	}
	if err != nil {
		_ = flock.Release(lock)
		return Account{}, nil, err
	}
	return a, sync.OnceFunc(func() { _ = flock.Release(lock) }), nil
}

func listedAccount(getenv func(string) string, harness, name string) (Account, error) {
	if err := UnknownAccounts(harness); err != nil {
		return Account{}, fmt.Errorf("%w: %v", state.ErrNotFound, err)
	}
	listed, err := LoadAccounts(getenv)
	if err != nil {
		return Account{}, err
	}
	for _, a := range listed {
		if a.Harness == harness && a.Name == name {
			return a, nil
		}
	}
	return Account{}, fmt.Errorf("%w: accounts.json has no account %s", state.ErrNotFound, state.AccountLabel(harness, name))
}

func SignInHeld(getenv func(string) string, a Account) (bool, error) {
	path, err := signInFile(getenv, a)
	if err != nil {
		return false, err
	}
	return flock.Held(path)
}

func signInFile(getenv func(string) string, a Account) (string, error) {
	path, err := accountsFile(getenv)
	return path + "." + a.Harness + "-" + a.Name + ".lock", err
}

func accountsFile(getenv func(string) string) (string, error) {
	path, err := AccountsPath(getenv)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	} else if _, lerr := os.Lstat(path); errors.Is(err, fs.ErrNotExist) && lerr == nil {
		return "", fmt.Errorf("%w: %s is a link to a file that does not exist", state.ErrConflict, path)
	}
	return path, nil
}

func updateAccounts(getenv func(string) string, removed *Account, after func(Account) error, change func([]Account, []accountsEntry) ([]accountsEntry, error)) error {
	path, err := accountsFile(getenv)
	if err != nil {
		return err
	}
	release, err := flock.Hold(path + ".lock")
	if err != nil {
		return err
	}
	defer release()
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		raw, err = []byte("{}"), nil
	}
	if err != nil {
		return err
	}
	old := raw
	listed, top, err := knownAccounts(raw, getenv("HOME"))
	if err == nil {
		top, err = change(listed, top)
	} else {
		err = fmt.Errorf("%w: %s: %v", state.ErrInvalid, path, err)
	}
	if err != nil {
		return err
	}
	if raw, err = joinAccounts(top); err != nil {
		return err
	}
	if _, _, err := knownAccounts(raw, getenv("HOME")); err != nil {
		return fmt.Errorf("%w: %s would have a fault: %v", state.ErrConflict, path, err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	if err := writeAccounts(path, out.Bytes()); err != nil || after == nil {
		return err
	}
	if err = after(*removed); err == nil {
		return nil
	}
	now, back := os.ReadFile(path)
	if back == nil && !bytes.Equal(now, out.Bytes()) {
		back = errors.New("the file was changed meanwhile")
	}
	if back == nil {
		back = writeAccounts(path, old)
	}
	if back != nil {
		return fmt.Errorf("%w; %s could not be put back into accounts.json and is no longer listed, so write it into the file again with its folder %s: %v", err, state.AccountLabel(removed.Harness, removed.Name), removed.Folder, back)
	}
	return err
}

func writeAccounts(path string, b []byte) error {
	return fsx.WriteFile(path, 0o600, func(w io.Writer) error {
		_, err := w.Write(b)
		return err
	})
}

func knownAccounts(raw []byte, home string) ([]Account, []accountsEntry, error) {
	top, err := accountsEntries(bytes.TrimPrefix(raw, []byte("\ufeff")))
	if err != nil {
		return nil, nil, err
	}
	listed, _, err := parseAccounts(raw, home)
	return listed, top, err
}

func accountsEntries(raw []byte) ([]accountsEntry, error) {
	if !json.Valid(raw) {
		return nil, errors.New("not JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, _ := dec.Token(); t != json.Delim('{') {
		return nil, errors.New(`want {"claude":{"NAME":"FOLDER"}}`)
	}
	var out []accountsEntry
	for dec.More() {
		t, _ := dec.Token()
		e := accountsEntry{}
		e.key, _ = t.(string)
		if err := dec.Decode(&e.value); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func joinAccounts(entries []accountsEntry) ([]byte, error) {
	out := []byte{'{'}
	for i, e := range entries {
		if i > 0 {
			out = append(out, ',')
		}
		key, err := json.Marshal(e.key)
		if err != nil {
			return nil, err
		}
		out = append(append(append(out, key...), ':'), e.value...)
	}
	return append(out, '}'), nil
}
