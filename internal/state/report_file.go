package state

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/inbox"
)

const (
	FileWaiting = "waiting"
	FileArrived = "arrived"
	FileLeftOut = "left_out"
)

const (
	MaxReportFile       = 32 << 20
	MaxReportFiles      = 20
	MaxReportFileBytes  = 64 << 20
	MaxAttemptFiles     = 200
	MaxAttemptFileBytes = 256 << 20

	maxFilePath    = 4096
	maxPathRewrite = 20
)

var (
	FileSum = regexp.MustCompile(`^[0-9a-f]{64}$`)
	picture = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|bmp|svg)`)
)

type ReportFile struct {
	ID      int64
	Report  int64
	Attempt int64
	Source  string
	Place   string
	Size    int64
	SHA256  string
	State   string
	Why     string
}

type ItemFile struct {
	Path   string `json:"path,omitempty"`
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Why    string `json:"why,omitempty"`
}

func NamedFiles(body string, have func(string) bool) (out, unclear []string) {
	add := func(p string) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, m := range DeliveredLine.FindAllStringSubmatch(body, -1) {
		v := strings.TrimSpace(strings.Trim(strings.TrimSpace(m[1]), "`\"'*<>"))
		if absolutePath.MatchString(v) && have(v) {
			add(v)
			continue
		}
		tokens := pathTokens(m[1])
		for _, p := range tokens {
			add(p)
		}
		if len(tokens) == 0 && absolutePath.MatchString(v) && len(pictureEnds(v)) == 0 {
			unclear = append(unclear, v)
		}
	}
	starts := absolutePathRun.FindAllStringIndex(body, -1)
	starts = slices.DeleteFunc(starts, func(at []int) bool { return at[0] > 0 && !pathStartsHere(body[:at[0]]) })
	for i, at := range starts {
		text := body[at[0]:]
		if i+1 < len(starts) {
			text = body[at[0]:starts[i+1][0]]
		}
		text, _, _ = strings.Cut(text, "\n")
		if !absolutePath.MatchString(text) {
			continue
		}
		ends := pictureEnds(text)
		if n := slices.IndexFunc(ends, func(end int) bool { return have(text[:end]) }); n >= 0 {
			add(text[:ends[n]])
			continue
		}
		if p, ok := pathToken(body, at[0], at[1]); ok && slices.Contains(pictureEnds(p), len(p)) {
			add(p)
			continue
		}
		if ends = pictureEnds(text[:closedAt(body[:at[0]], text)]); len(ends) > 0 {
			unclear = append(unclear, text[:ends[0]])
		}
	}
	return out, unclear
}

func pictureEnds(text string) (ends []int) {
	for _, at := range picture.FindAllStringIndex(text, -1) {
		if at[1] <= maxFilePath && pathEndsHere(text[at[1]:]) {
			ends = append(ends, at[1])
		}
	}
	slices.Reverse(ends)
	return ends
}

func closedAt(before, text string) int {
	opener, _ := utf8.DecodeLastRuneInString(before)
	closer, ok := map[rune]string{'"': `"`, '\'': "'", '`': "`", '(': ")", '[': "]", '<': ">", '{': "}"}[opener]
	for i := 0; ok && i < len(text); i++ {
		if text[i] == closer[0] && pathEndsHere(text[i+1:]) {
			return i
		}
	}
	return len(text)
}

type FileBudget struct {
	named, files           int
	reportBytes, fileBytes int64
	sums                   map[string]bool
}

func (b *FileBudget) Fits(size int64) string {
	switch {
	case b.named >= MaxReportFiles:
		return fmt.Sprintf("a report carries at most %d files", MaxReportFiles)
	case size > MaxReportFile:
		return fmt.Sprintf("it is larger than %d MiB", MaxReportFile>>20)
	case b.reportBytes+size > MaxReportFileBytes:
		return fmt.Sprintf("the files of one report are at most %d MiB together", MaxReportFileBytes>>20)
	case b.files >= MaxAttemptFiles:
		return fmt.Sprintf("an attempt carries at most %d files", MaxAttemptFiles)
	case b.fileBytes+size > MaxAttemptFileBytes:
		return fmt.Sprintf("the files of one attempt are at most %d MiB together", MaxAttemptFileBytes>>20)
	}
	return ""
}

func (b *FileBudget) Take(size int64, sum string) string {
	known := b.sums[sum]
	if known {
		b.files, b.fileBytes = b.files-1, b.fileBytes-size
	}
	why := b.Fits(size)
	if why == "" || known {
		b.files, b.fileBytes = b.files+1, b.fileBytes+size
	}
	if why == "" {
		b.named, b.reportBytes, b.sums[sum] = b.named+1, b.reportBytes+size, true
	}
	return why
}

func fileBudget(q queryer, attempt int64) (*FileBudget, error) {
	b := &FileBudget{sums: map[string]bool{}}
	files, err := reportFiles(q, `r.attempt_id = ? AND f.state != ?`, attempt, FileLeftOut)
	for _, f := range files {
		if !b.sums[f.SHA256] {
			b.sums[f.SHA256] = true
			b.files, b.fileBytes = b.files+1, b.fileBytes+f.Size
		}
	}
	return b, err
}

func (s *Store) FileBudget(ctx context.Context, attempt int64) (*FileBudget, error) {
	return fileBudget(dbQueryer{ctx, s.db}, attempt)
}

type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

type dbQueryer struct {
	ctx context.Context
	db  *sql.DB
}

func (q dbQueryer) Query(query string, args ...any) (*sql.Rows, error) {
	return q.db.QueryContext(q.ctx, query, args...)
}

func reportFiles(q queryer, where string, args ...any) ([]ReportFile, error) {
	rows, err := q.Query(`SELECT f.id, f.report_id, r.attempt_id, f.source, f.place, f.size, f.sha256, f.state, f.why FROM report_file f JOIN report r ON r.id = f.report_id WHERE `+where+` ORDER BY f.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReportFile
	for rows.Next() {
		var f ReportFile
		if err := rows.Scan(&f.ID, &f.Report, &f.Attempt, &f.Source, &f.Place, &f.Size, &f.SHA256, &f.State, &f.Why); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) ReportFiles(ctx context.Context, report int64) ([]ReportFile, error) {
	return reportFiles(dbQueryer{ctx, s.db}, `f.report_id = ?`, report)
}

func (s *Store) WaitingFiles(ctx context.Context, attempt int64) ([]ReportFile, error) {
	return reportFiles(dbQueryer{ctx, s.db}, `f.state = ? AND (? = 0 OR r.attempt_id = ?)`, FileWaiting, attempt, attempt)
}

func (s *Store) SendableFiles(ctx context.Context) ([]ReportFile, error) {
	return reportFiles(dbQueryer{ctx, s.db}, `f.state = ? AND r.id <= (SELECT report FROM cache)
		AND NOT EXISTS (SELECT 1 FROM outbox WHERE json_extract(item, '$.kind') = 'report' AND json_extract(item, '$.attempt') = r.attempt_id)`, FileWaiting)
}

func (s *Store) RunnerFile(ctx context.Context, runnerID, attempt int64, sum string) (ReportFile, error) {
	files, err := reportFiles(dbQueryer{ctx, s.db}, `r.attempt_id = ? AND f.sha256 = ? AND (SELECT runner_id FROM attempt WHERE id = r.attempt_id) = ?`, attempt, sum, runnerID)
	if err != nil {
		return ReportFile{}, err
	}
	if !FileSum.MatchString(sum) || len(files) == 0 {
		return ReportFile{}, fmt.Errorf("%w: no report of attempt %s names this file", ErrNotFound, AttemptRef(attempt))
	}
	best := files[len(files)-1]
	for _, f := range files {
		if f.State == FileWaiting {
			return f, nil
		}
		if f.State == FileArrived {
			best = f
		}
	}
	return best, nil
}

func addFile(tx *sql.Tx, f ReportFile) error {
	_, err := tx.Exec(`INSERT INTO report_file(report_id, source, place, size, sha256, state, why) VALUES (?, ?, ?, ?, ?, ?, ?)`, f.Report, f.Source, f.Place, f.Size, f.SHA256, f.State, f.Why)
	return err
}

func (s *Store) Cached(ctx context.Context) (is bool, err error) {
	return is, s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM cache)`).Scan(&is)
}

func (s *Store) takeFiles(tx *sql.Tx, r Runner, rep Report, named []ItemFile) error {
	if len(named) == 0 {
		return nil
	}
	left, err := fileBudget(tx, rep.AttemptID)
	if err != nil {
		return err
	}
	have, err := reportFiles(tx, `r.attempt_id = ?`, rep.AttemptID)
	if err != nil {
		return err
	}
	dir := path.Join("reports", TaskRef(rep.TaskID), AttemptRef(rep.AttemptID))
	var files []ReportFile
	for _, n := range named[:min(len(named), MaxReportFiles+1)] {
		f := ReportFile{Report: rep.ID, Source: n.Path, Size: n.Size, SHA256: n.SHA256, State: FileWaiting, Why: cleanDetail(n.Why)}
		switch {
		case n.Path == "" && f.Why != "":
		case !absolutePath.MatchString(n.Path), len(n.Path) > maxFilePath, strings.ContainsFunc(n.Path, unicode.IsControl), !strings.Contains(rep.Body, n.Path):
			f.Source, f.Why = "", "the runner described a file that the report does not name"
		case f.Why != "":
		case n.Size < 0 || !FileSum.MatchString(n.SHA256):
			f.Why = "the runner gave no readable size and hash for it"
		default:
			f.Why = left.Take(n.Size, n.SHA256)
		}
		if f.Why != "" {
			f.Size, f.SHA256, f.State = 0, "", FileLeftOut
		} else if i := slices.IndexFunc(have, func(h ReportFile) bool { return h.SHA256 == f.SHA256 && h.State != FileLeftOut }); i >= 0 {
			f.Place, f.Size, f.State = have[i].Place, have[i].Size, have[i].State
		} else {
			f.Place = path.Join(dir, freeName(n.Path, have))
			have = append(have, f)
		}
		if err := addFile(tx, f); err != nil {
			return err
		}
		files = append(files, f)
	}
	if more := len(named) - MaxReportFiles - 1; more > 0 {
		files = append(files, ReportFile{State: FileLeftOut, Why: strconv.Itoa(more) + " more files that the runner described are left out"})
	}
	body := movedPaths(rep.Body, files, s.home)
	for _, f := range files {
		if f.State == FileLeftOut {
			body += notHere(f, r.Name)
		}
	}
	_, err = tx.Exec(`UPDATE report SET body = ? WHERE id = ?`, body, rep.ID)
	return err
}

func notHere(f ReportFile, runner string) string {
	what := f.Source + " stayed on runner " + runner
	switch {
	case f.Source == "":
		what = "from runner " + runner
	case f.Place != "":
		what = f.Place + " (" + f.Source + " on runner " + runner + ")"
	}
	return "\n\nNot on this machine: " + what + ": " + f.Why + "."
}

func freeName(source string, have []ReportFile) string {
	name := inbox.ClipName(inbox.SafeName(source))
	if stem, _, _ := strings.Cut(name, "."); deviceNames[strings.ToLower(stem)] {
		name = "file-" + name
	}
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 2; slices.ContainsFunc(have, func(h ReportFile) bool { return strings.EqualFold(path.Base(h.Place), name) }); n++ {
		name = stem + "-" + strconv.Itoa(n) + ext
	}
	return name
}

func movedPaths(body string, files []ReportFile, home string) string {
	files = slices.DeleteFunc(slices.Clone(files), func(f ReportFile) bool { return f.Source == "" })
	slices.SortStableFunc(files, func(a, b ReportFile) int { return len(b.Source) - len(a.Source) })
	used := make([]int, len(files))
	var out strings.Builder
	for i := 0; i < len(body); {
		n := slices.IndexFunc(files, func(f ReportFile) bool {
			return strings.HasPrefix(body[i:], f.Source) && (i == 0 || pathStartsHere(body[:i])) && pathEndsHere(body[i+len(f.Source):])
		})
		if n < 0 || used[n] >= maxPathRewrite {
			out.WriteByte(body[i])
			i++
			continue
		}
		used[n]++
		if files[n].Place == "" {
			out.WriteString(files[n].Source)
		} else {
			out.WriteString(filepath.Join(home, filepath.FromSlash(files[n].Place)))
		}
		i += len(files[n].Source)
	}
	return out.String()
}

func pathEndsHere(after string) bool {
	after = strings.TrimLeft(after, ".")
	r, _ := utf8.DecodeRuneInString(after)
	return after == "" || !unicode.IsLetter(r) && !unicode.IsNumber(r) && !strings.ContainsRune(`/\_-`, r)
}

func (s *Store) SettleFile(ctx context.Context, attempt int64, sum, why string) (settled int, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		settled, err = s.settleTx(tx, attempt, sum, why)
		return err
	})
	return settled, err
}

func (s *Store) settleTx(tx *sql.Tx, attempt int64, sum, why string) (int, error) {
	files, err := reportFiles(tx, `r.attempt_id = ? AND f.sha256 = ? AND f.state = ?`, attempt, sum, FileWaiting)
	if err != nil {
		return 0, err
	}
	to, kind := FileArrived, "report.file_arrived"
	if why = cleanDetail(why); why != "" {
		to, kind = FileLeftOut, "report.file_left_out"
	}
	for _, f := range files {
		if _, err := tx.Exec(`UPDATE report_file SET state = ?, why = ? WHERE id = ?`, to, why, f.ID); err != nil {
			return 0, err
		}
		var task int64
		var runner string
		if err := tx.QueryRow(`SELECT a.task_id, COALESCE(r.name, '') FROM attempt a LEFT JOIN runner r ON r.id = a.runner_id WHERE a.id = ?`, attempt).Scan(&task, &runner); err != nil {
			return 0, err
		}
		f.Why = why
		if why != "" && f.Place != "" {
			if _, err := tx.Exec(`UPDATE report SET body = body || ? WHERE id = ?`, notHere(f, runner), f.Report); err != nil {
				return 0, err
			}
		}
		detail := ReportRef(f.Report) + " " + inbox.SafeName(f.Source)
		if why != "" {
			detail += ": " + why
		}
		if err := emit(tx, s.stamp(), kind, task, detail); err != nil {
			return 0, err
		}
	}
	return len(files), nil
}

func (s *Store) loseFilesTx(tx *sql.Tx, r Runner) error {
	files, err := reportFiles(tx, `f.state = ? AND (SELECT runner_id FROM attempt WHERE id = r.attempt_id) = ?`, FileWaiting, r.ID)
	if err != nil {
		return err
	}
	for _, f := range files {
		if _, err := s.settleTx(tx, f.Attempt, f.SHA256, "the runner was removed before the file arrived"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) addReportFiles(tx *sql.Tx, rep Report, err error, files []ReportFile) (Report, error) {
	for _, f := range files {
		if err != nil {
			return rep, err
		}
		f.Report = rep.ID
		err = addFile(tx, f)
	}
	return rep, err
}

func itemFiles(tx *sql.Tx, after int64) (map[int64][]ItemFile, error) {
	files, err := reportFiles(tx, `f.report_id > ?`, after)
	out := map[int64][]ItemFile{}
	for _, f := range files {
		out[f.Report] = append(out[f.Report], ItemFile{Path: f.Source, Size: f.Size, SHA256: f.SHA256, Why: f.Why})
	}
	return out, err
}
