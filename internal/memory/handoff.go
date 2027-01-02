package memory

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	HandoffFile    = "handoff.md"
	HandoffArchive = "memory/archive/handoffs"
)

var pictureExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".mp4": true}

type Clutter struct {
	Pictures     int
	PictureBytes int64
	Handoffs     int
}

func Leftovers(home string) (Clutter, error) {
	var c Clutter
	var newest time.Time
	var current string
	var handoffs []string
	root := filepath.Join(home, "memory")
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !e.Type().IsRegular() {
			return nil
		}
		name := e.Name()
		picture := pictureExts[strings.ToLower(filepath.Ext(name))]
		note := filepath.Dir(p) == root && strings.HasSuffix(name, ".md") && (name == HandoffFile || strings.HasPrefix(name, "handoff-"))
		if !picture && !note {
			return nil
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if picture {
			c.Pictures++
			c.PictureBytes += info.Size()
			return nil
		}
		if name != HandoffFile {
			handoffs = append(handoffs, name)
		}
		if current == "" || info.ModTime().After(newest) || name == HandoffFile && info.ModTime().Equal(newest) {
			current, newest = name, info.ModTime()
		}
		return nil
	})
	for _, name := range handoffs {
		if name != current {
			c.Handoffs++
		}
	}
	return c, err
}

func ArchiveHandoff(home string) error {
	src := filepath.Join(home, "memory", HandoffFile)
	info, err := os.Stat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil
	}
	note, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	dir := filepath.Join(home, filepath.FromSlash(HandoffArchive))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	stem := "handoff-" + info.ModTime().UTC().Format("20060102T150405Z")
	for n := 1; ; n++ {
		path := filepath.Join(dir, stem+".md")
		if n > 1 {
			path = filepath.Join(dir, fmt.Sprintf("%s-%d.md", stem, n))
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
		if errors.Is(err, fs.ErrExist) {
			if kept, err := os.ReadFile(path); err == nil && bytes.Equal(kept, note) {
				return nil
			}
			continue
		}
		if err != nil {
			return err
		}
		_, err = f.Write(note)
		if err = errors.Join(err, f.Close()); err != nil {
			_ = os.Remove(path)
			return err
		}
		return os.Chtimes(path, time.Time{}, info.ModTime())
	}
}
