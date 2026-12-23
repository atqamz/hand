package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/fsx"
)

const (
	KeyFile  = "secret.key"
	madeFile = "secret.made"
	lockFile = "secret.lock"
	keySize  = 32
)

var (
	ErrNoKey   = errors.New("the key file is missing")
	ErrBadKey  = errors.New("the key file is damaged")
	ErrOpenKey = errors.New("the key file is readable by other users")
	ErrSealed  = errors.New("this key cannot open the stored value")
)

type Key struct{ aead cipher.AEAD }

func Load(root string) (Key, error) {
	path := filepath.Join(root, KeyFile)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Key{}, fmt.Errorf("%w: %s", ErrNoKey, path)
	}
	if err != nil {
		return Key{}, err
	}
	if !info.Mode().IsRegular() {
		return Key{}, fmt.Errorf("%w: %s is not a regular file", ErrBadKey, path)
	}
	if openToOthers(info) {
		return Key{}, fmt.Errorf("%w: %s; run `chmod 600` on it, and change the values if another user may have read it", ErrOpenKey, path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Key{}, err
	}
	if len(raw) != keySize {
		return Key{}, fmt.Errorf("%w: %s is not %d bytes; restore it from your copy", ErrBadKey, path, keySize)
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return Key{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return Key{}, err
	}
	return Key{aead}, nil
}

func Create(root string, valuesExist bool) (Key, error) {
	lock, err := os.OpenFile(filepath.Join(root, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return Key{}, err
	}
	defer flock.Release(lock)
	if _, err := flock.Lock(lock, true); err != nil {
		return Key{}, err
	}
	key, err := Load(root)
	if !errors.Is(err, ErrNoKey) {
		return key, err
	}
	if valuesExist {
		return Key{}, fmt.Errorf("%w, and this fleet holds values made with it; restore %s, or remove each of those secrets with `hand secret remove` and add it again", ErrNoKey, filepath.Join(root, KeyFile))
	}
	made := filepath.Join(root, madeFile)
	if _, err := os.Lstat(made); err == nil {
		return Key{}, fmt.Errorf("%w, and a key was made here before; restore %s, or delete %s to make a new one and type every value of every fleet again", ErrNoKey, filepath.Join(root, KeyFile), made)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Key{}, err
	}
	raw := make([]byte, keySize)
	if _, err := rand.Read(raw); err != nil {
		return Key{}, err
	}
	for _, f := range []struct {
		path string
		data []byte
	}{{made, nil}, {filepath.Join(root, KeyFile), raw}} {
		if err := fsx.WriteFile(f.path, 0o600, func(w io.Writer) error { _, err := w.Write(f.data); return err }); err != nil {
			return Key{}, err
		}
	}
	if err := fsx.SyncDir(root); err != nil {
		return Key{}, err
	}
	return Load(root)
}

func (k Key) Seal(plain []byte, bind ...string) ([]byte, error) {
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return k.aead.Seal(nonce, nonce, plain, bound(bind)), nil
}

func (k Key) Open(sealed []byte, bind ...string) ([]byte, error) {
	n := k.aead.NonceSize()
	if len(sealed) < n {
		return nil, ErrSealed
	}
	plain, err := k.aead.Open(nil, sealed[:n], sealed[n:], bound(bind))
	if err != nil {
		return nil, ErrSealed
	}
	return plain, nil
}

func bound(parts []string) []byte {
	var out []byte
	for _, p := range parts {
		out = fmt.Appendf(out, "%d:%s", len(p), p)
	}
	return out
}
