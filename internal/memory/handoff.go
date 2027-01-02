package memory

import (
	"errors"
	"io/fs"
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
