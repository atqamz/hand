package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

const exportFormatVersion = 2

var exportPlainDirs = []string{"memory", "plans", "reports", "shots", "inbox"}

var exportRecordFiles = []string{"tasks.jsonl", "attempts.jsonl", "decisions.jsonl", "reports.jsonl", "messages.jsonl", "replies.jsonl", "timers.jsonl", "events.jsonl"}

type exportManifest struct {
	Format      int                 `json:"format"`
	HandVersion string              `json:"hand_version"`
	HandCommit  string              `json:"hand_commit"`
	Fleet       exportManifestFleet `json:"fleet"`
	WithFiles   bool                `json:"with_files"`
	Counts      state.ExportCounts  `json:"counts"`
	Files       []exportFileEntry   `json:"files"`
}

type exportManifestFleet struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type exportFileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Copied bool   `json:"copied"`
}

func init() {
	fleetCommands["export"] = cmdFleetExport
}

func cmdFleetExport(r *runner, args []string) error {
	set := flags("fleet export")
	out := set.String("out", "", "new or empty directory to write the export into")
	withFiles := set.Bool("with-files", false, "copy memory/, plans/, reports/, shots/ and inbox/ files into the export")
	pos, err := parseArgs(set, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError{fmt.Sprintf("fleet export: want no positional arguments, got %d", len(pos))}
	}
	if *out == "" {
		return usageError{"fleet export: --out DIR is required"}
	}
	home, err := resolveHome(r.env, r.home, r.getwd)
	if err != nil {
		return err
	}
	if home == "" {
		return fmt.Errorf("%w: not inside a fleet home; cd into one or pass --home DIR", state.ErrNotFound)
	}
	db := filepath.Join(home, "hand.db")
	if _, err := os.Stat(db); err != nil {
		return fmt.Errorf("%w: no hand home at %s; run `hand init`", state.ErrNotFound, home)
	}
	raw, err := filepath.Abs(*out)
	if err != nil {
		return err
	}
	if fi, err := os.Lstat(raw); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: --out %s is a symbolic link", state.ErrConflict, raw)
	}
	dir, err := canonical(*out)
	if err != nil {
		return err
	}
	if sameOrInside(home, dir) {
		return fmt.Errorf("%w: --out %s is inside the fleet home %s; choose a directory outside the fleet so the export writes nothing to it", state.ErrConflict, dir, home)
	}
	existed := false
	var dirMode os.FileMode
	if fi, err := os.Lstat(dir); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return fmt.Errorf("%w: --out %s exists and is not a directory", state.ErrConflict, dir)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return fmt.Errorf("%w: --out %s exists and is not empty (%d entries)", state.ErrConflict, dir, len(entries))
		}
		existed = true
		dirMode = fi.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	st, err := state.OpenExport(db)
	if err != nil {
		return err
	}
	defer st.Close()
	var created []string
	cleanup := func() {
		for _, name := range exportRecordFiles {
			_ = os.Remove(filepath.Join(dir, name))
		}
		for i := len(created) - 1; i >= 0; i-- {
			_ = os.Remove(created[i])
		}
		if existed {
			_ = os.Chmod(dir, dirMode)
		}
	}
	if !existed {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		created = append(created, dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		cleanup()
		return err
	}
	ctx := r.ctx()
	res, err := st.ExportRecords(ctx, dir)
	if err != nil {
		cleanup()
		return err
	}
	files, err := exportPlainFiles(home, dir, *withFiles, &created)
	if err != nil {
		cleanup()
		return err
	}
	m := exportManifest{
		Format:      exportFormatVersion,
		HandVersion: Version,
		HandCommit:  commit(),
		Fleet:       exportManifestFleet{ID: res.FleetID, Name: res.FleetName},
		WithFiles:   *withFiles,
		Counts:      res.Counts,
		Files:       files,
	}
	if err := writeExportManifest(filepath.Join(dir, "manifest.json"), m); err != nil {
		cleanup()
		return err
	}
	var d toon.Doc
	d.Field("out", dir)
	d.Field("fleet", res.FleetName)
	d.Field("id", res.FleetID)
	d.Field("format", strconv.Itoa(exportFormatVersion))
	d.Bool("with_files", *withFiles)
	d.Field("private", "the export holds private text; keep the directory readable only by you and delete it when done")
	d.Rows("counts", []string{"type", "count"}, [][]string{
		{"tasks", strconv.FormatInt(res.Counts.Tasks, 10)},
		{"attempts", strconv.FormatInt(res.Counts.Attempts, 10)},
		{"decisions", strconv.FormatInt(res.Counts.Decisions, 10)},
		{"reports", strconv.FormatInt(res.Counts.Reports, 10)},
		{"messages", strconv.FormatInt(res.Counts.Messages, 10)},
		{"replies", strconv.FormatInt(res.Counts.Replies, 10)},
		{"timers", strconv.FormatInt(res.Counts.Timers, 10)},
		{"events", strconv.FormatInt(res.Counts.Events, 10)},
	})
	d.Field("files", strconv.Itoa(len(files)))
	return r.print(&d)
}

func sameOrInside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func exportPlainFiles(home, out string, copyFiles bool, created *[]string) ([]exportFileEntry, error) {
	var paths []string
	for _, name := range exportPlainDirs {
		root := filepath.Join(home, name)
		fi, err := os.Lstat(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() {
			continue
		}
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(home, path)
			if err != nil {
				return err
			}
			paths = append(paths, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(paths)
	files := make([]exportFileEntry, 0, len(paths))
	for _, rel := range paths {
		entry, err := exportOneFile(home, out, rel, copyFiles, created)
		if err != nil {
			return nil, err
		}
		files = append(files, entry)
	}
	return files, nil
}

func exportMkdirAll(path, out string, created *[]string) error {
	var missing []string
	for p := path; ; p = filepath.Dir(p) {
		if p == out || p == filepath.Dir(p) {
			break
		}
		_, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, p)
			continue
		}
		if err != nil {
			return err
		}
		break
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], 0o700); err != nil {
			return err
		}
		*created = append(*created, missing[i])
	}
	return nil
}

func exportOneFile(home, out, rel string, copyFiles bool, created *[]string) (exportFileEntry, error) {
	entry := exportFileEntry{Path: rel, Copied: copyFiles}
	p := filepath.Join(home, filepath.FromSlash(rel))
	fi, err := os.Lstat(p)
	if err != nil {
		return entry, err
	}
	if !fi.Mode().IsRegular() {
		return entry, fmt.Errorf("%w: %s is not a regular file", state.ErrInvalid, rel)
	}
	in, err := os.OpenFile(p, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return entry, err
	}
	defer in.Close()
	got, err := in.Stat()
	if err != nil {
		return entry, err
	}
	if !got.Mode().IsRegular() || !os.SameFile(fi, got) {
		return entry, fmt.Errorf("%w: %s changed while it was being read", state.ErrInvalid, rel)
	}
	h := sha256.New()
	var dst *os.File
	var dstPath string
	if copyFiles {
		dstPath = filepath.Join(out, filepath.FromSlash(rel))
		if err := exportMkdirAll(filepath.Dir(dstPath), out, created); err != nil {
			return entry, err
		}
		dst, err = os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return entry, err
		}
		*created = append(*created, dstPath)
	}
	var w io.Writer = h
	if dst != nil {
		w = io.MultiWriter(h, dst)
	}
	n, err := io.Copy(w, in)
	if dst != nil {
		cerr := dst.Close()
		if err == nil {
			err = cerr
		}
	}
	if err != nil {
		if dstPath != "" {
			_ = os.Remove(dstPath)
		}
		return entry, err
	}
	entry.Size = n
	entry.SHA256 = hex.EncodeToString(h.Sum(nil))
	return entry, nil
}

func writeExportManifest(path string, m exportManifest) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	werr := enc.Encode(m)
	cerr := f.Close()
	err = errors.Join(werr, cerr)
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
