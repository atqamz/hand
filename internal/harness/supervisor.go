package harness

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/agydb"
	"github.com/atqamz/hand/internal/lazy"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/state"
)

var (
	uuidPattern    = lazy.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	sessionPattern = lazy.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)
	opencodeID     = lazy.MustCompile(`^ses_hand[0-9a-f]{26}$`)
)

func SupervisorArgv(bin string, s Spec, session, prompt, dir string, resume bool) ([]string, error) {
	argv, err := supervisorArgv(bin, s, session, prompt, dir, resume)
	if err != nil {
		return nil, err
	}
	if err := checkCommandLine(runtime.GOOS, argv); err != nil {
		return nil, err
	}
	return argv, nil
}

func supervisorArgv(bin string, s Spec, session, prompt, dir string, resume bool) ([]string, error) {
	if err := CheckSupervisor(s); err != nil {
		return nil, err
	}
	if resume {
		if prompt != "" {
			return nil, fmt.Errorf("%w: a resumed supervisor takes no launch prompt", state.ErrInvalid)
		}
		if !sessionPattern.MatchString(session) {
			return nil, fmt.Errorf("%w: resume needs a session id of letters, digits, '_' and '-', not %q", state.ErrInvalid, session)
		}
	} else {
		if err := CheckPrompt(s.Harness, prompt); err != nil {
			return nil, err
		}
		if s.Harness == "claude" && !uuidPattern.MatchString(session) {
			return nil, fmt.Errorf("%w: a new claude supervisor needs a UUID session id, not %q", state.ErrInvalid, session)
		}
		if s.Harness == "opencode" && !opencodeID.MatchString(session) {
			return nil, fmt.Errorf("%w: a new opencode supervisor needs a ses_hand session id, not %q", state.ErrInvalid, session)
		}
		if s.Harness != "claude" && s.Harness != "opencode" && session != "" {
			return nil, fmt.Errorf("%w: %s picks its own session id; pass none", state.ErrInvalid, s.Harness)
		}
	}
	if err := checkDir(s, dir); err != nil {
		return nil, err
	}
	switch s.Harness {
	case "claude":
		argv := []string{bin, "--dangerously-skip-permissions"}
		if resume {
			argv = append(argv, "--resume", session)
		} else {
			argv = append(argv, "--session-id", session)
		}
		if s.Model != "" {
			argv = append(argv, "--model", s.Model)
		}
		if s.Effort != "" {
			argv = append(argv, "--effort", s.Effort)
		}
		if !resume {
			argv = append(argv, prompt)
		}
		return argv, nil
	case "codex":
		argv := []string{bin}
		if resume {
			argv = append(argv, "resume")
		}
		argv = append(argv, "--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", dir)
		if s.Model != "" {
			argv = append(argv, "-m", s.Model)
		}
		if s.Effort != "" {
			argv = append(argv, "-c", "model_reasoning_effort="+s.Effort)
		}
		if resume {
			return append(argv, session), nil
		}
		return append(argv, prompt), nil
	case "opencode":
		if resume {
			return []string{bin, "--standalone", "--auto", "--session", session}, nil
		}
		return []string{bin, "--standalone", "--auto", "--session", session, "--prompt", prompt}, nil
	case "agy":
		argv := []string{bin, "--model", s.Model, "--dangerously-skip-permissions"}
		if resume {
			return append(argv, "--conversation", session), nil
		}
		return append(argv, "-i", prompt), nil
	case "omp":
		argv := []string{bin, "--auto-approve", "--no-title"}
		if s.Model != "" {
			argv = append(argv, "--model", s.Model)
		}
		if s.Effort != "" {
			argv = append(argv, "--thinking", s.Effort)
		}
		if resume {
			return append(argv, "--resume", session), nil
		}
		return append(argv, "--", prompt), nil
	case "commandcode":
		argv := commandCodeArgv(bin, s)
		if resume {
			return append(argv, "--resume", session), nil
		}
		return append(argv, prompt), nil
	}
	return nil, fmt.Errorf("%w: harness %q has no launch command", state.ErrInvalid, s.Harness)
}

func OmpSession(agentDir, cwd string, since time.Time, marker string) (string, error) {
	return OmpSessionContext(context.Background(), agentDir, cwd, since, marker)
}

func OmpSessionContext(ctx context.Context, agentDir, cwd string, since time.Time, marker string) (string, error) {
	return jsonlSessionContext(ctx, filepath.Join(agentDir, "sessions"), cwd, since, marker, nil)
}

func jsonlSession(base, cwd string, since time.Time, marker string, skip func(name string) bool) (string, error) {
	return jsonlSessionContext(context.Background(), base, cwd, since, marker, skip)
}

func jsonlSessionContext(ctx context.Context, base, cwd string, since time.Time, marker string, skip func(name string) bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dirs, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var files []string
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		entries, err := os.ReadDir(filepath.Join(base, dir.Name()))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jsonl") && (skip == nil || !skip(entry.Name())) {
				files = append(files, filepath.Join(base, dir.Name(), entry.Name()))
			}
		}
	}
	want := realPath(cwd)
	var id string
	var newest time.Time
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		gotID, at, from, err := sessionMeta(file)
		if err != nil {
			continue
		}
		if from == "" || realPath(from) != want || at.Before(since) || (id != "" && !at.Before(newest)) {
			continue
		}
		ok, err := messageLaunched(file, marker)
		if err != nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if ok {
			id, newest = gotID, at
		}
	}
	return id, nil
}

func sessionMeta(file string) (string, time.Time, string, error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", time.Time{}, "", nil
	}
	if err != nil {
		return "", time.Time{}, "", err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, promptScan))
	for {
		var line struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			Cwd       string `json:"cwd"`
			Timestamp string `json:"timestamp"`
		}
		if err := dec.Decode(&line); err != nil {
			return "", time.Time{}, "", nil
		}
		if line.Type != "session" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, line.Timestamp)
		if err != nil {
			return "", time.Time{}, "", nil
		}
		return line.ID, at, line.Cwd, nil
	}
}

func messageLaunched(file, marker string) (bool, error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, promptScan))
	for {
		var rec struct {
			Type    string `json:"type"`
			Message struct {
				Role    string `json:"role"`
				Content blocks `json:"content"`
			} `json:"message"`
		}
		if err := dec.Decode(&rec); err != nil {
			return false, nil
		}
		if rec.Type != "message" || rec.Message.Role != "user" {
			continue
		}
		for _, text := range rec.Message.Content {
			if launches(text, marker) {
				return true, nil
			}
		}
	}
}

type blocks []string

func (b *blocks) UnmarshalJSON(data []byte) error {
	var one string
	if json.Unmarshal(data, &one) == nil {
		*b = blocks{one}
		return nil
	}
	var many []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	for _, m := range many {
		*b = append(*b, m.Text)
	}
	return nil
}

func CommandCodeSession(commandCodeHome, cwd string, since time.Time, marker string) (string, error) {
	return CommandCodeSessionContext(context.Background(), commandCodeHome, cwd, since, marker)
}

func CommandCodeSessionContext(ctx context.Context, commandCodeHome, cwd string, since time.Time, marker string) (string, error) {
	return jsonlSessionContext(ctx, filepath.Join(commandCodeHome, "projects"), cwd, since, marker, func(name string) bool {
		return strings.HasSuffix(name, ".checkpoints.jsonl") || strings.HasSuffix(name, ".prompts.jsonl")
	})
}

func AgySession(dir, cwd string, since time.Time, marker string) (string, error) {
	return AgySessionContext(context.Background(), dir, cwd, since, marker)
}

func AgySessionContext(ctx context.Context, dir, cwd string, since time.Time, marker string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	want := realPath(cwd)
	var id string
	var newest time.Time
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name, ok := strings.CutSuffix(e.Name(), ".db")
		if !ok || e.IsDir() {
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.ModTime().Before(since) || !fi.ModTime().After(newest) {
			continue
		}
		ok, err = agyLaunched(ctx, filepath.Join(dir, e.Name()), want, marker)
		if err != nil {
			return "", err
		}
		if ok {
			id, newest = name, fi.ModTime()
		}
	}
	return id, nil
}

func agyLaunched(ctx context.Context, path, cwd, marker string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	db, err := agydb.Open(path)
	if err != nil {
		return false, nil
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	ws, err := agydb.WorkspaceContext(ctx, db)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	if ws != "" && realPath(ws) != cwd {
		return false, nil
	}
	steps, err := agydb.StepsContext(ctx, db)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	for _, s := range steps {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if s.Type == 14 {
			return launches(s.Text, marker), nil
		}
	}
	return false, nil
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func AgyConversations(getenv func(string) string) string {
	return filepath.Join(getenv("HOME"), ".gemini", "antigravity-cli", "conversations")
}

func NewSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func NewOpencodeSessionID() string {
	var b [13]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("ses_hand%x", b)
}

const promptScan = 1 << 20

func CodexSession(codexHome, cwd string, since time.Time, marker string) (string, error) {
	return CodexSessionContext(context.Background(), codexHome, cwd, since, marker)
}

func CodexSessionContext(ctx context.Context, codexHome, cwd string, since time.Time, marker string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var first string
	var firstAt time.Time
	today := time.Now()
	for day := since.Local(); ; day = day.AddDate(0, 0, 1) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		dir := filepath.Join(codexHome, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
		files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
		if err != nil {
			return "", err
		}
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			id, at, from, err := codexMeta(file)
			if err != nil {
				return "", err
			}
			if from != cwd || at.Before(since) || (first != "" && !at.Before(firstAt)) {
				continue
			}
			ok, err := codexLaunched(file, marker)
			if err != nil {
				return "", err
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if ok {
				first, firstAt = id, at
			}
		}
		if sameDay(day, today) || day.After(today) {
			return first, nil
		}
	}
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func launches(text, marker string) bool {
	return strings.HasPrefix(launchText(text), launchText(marker))
}

func launchText(s string) string {
	return strings.TrimLeft(s, "\" \t\r\n")
}

func codexLaunched(file, marker string) (bool, error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, promptScan))
	for {
		var rec struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if err := dec.Decode(&rec); err != nil {
			return false, nil
		}
		if rec.Type != "response_item" || rec.Payload.Type != "message" || rec.Payload.Role != "user" {
			continue
		}
		for _, c := range rec.Payload.Content {
			if launches(c.Text, marker) {
				return true, nil
			}
		}
	}
}

func codexMeta(file string) (string, time.Time, string, error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", time.Time{}, "", nil
	}
	if err != nil {
		return "", time.Time{}, "", err
	}
	defer f.Close()
	var line struct {
		Type    string `json:"type"`
		Payload struct {
			ID        string `json:"id"`
			Cwd       string `json:"cwd"`
			Timestamp string `json:"timestamp"`
		} `json:"payload"`
	}
	if err := json.NewDecoder(f).Decode(&line); err != nil || line.Type != "session_meta" {
		return "", time.Time{}, "", nil
	}
	at, err := time.Parse(time.RFC3339Nano, line.Payload.Timestamp)
	if err != nil {
		return "", time.Time{}, "", nil
	}
	return line.Payload.ID, at, line.Payload.Cwd, nil
}

func Opencode(ctx context.Context, bin, dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.Command(bin, args...)
	var out, errOut bytes.Buffer
	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = dir, &out, &errOut, time.Second
	proc.NoWindow(cmd)
	if err := proc.Patient(ctx, cmd); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		var exit *exec.ExitError
		if errors.As(err, &exit) && errOut.Len() > 0 {
			return out.Bytes(), fmt.Errorf("opencode %s %s: %v: %s", args[0], args[1], err, bytes.TrimSpace(errOut.Bytes()))
		}
		return out.Bytes(), fmt.Errorf("opencode %s %s: %w", args[0], args[1], err)
	}
	return out.Bytes(), nil
}

type opencodeModel struct {
	Provider string `json:"providerID"`
	ID       string `json:"id"`
	Variant  string `json:"variant,omitempty"`
}

func opencodeFailure(out []byte, err error) string {
	var reply struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(out, &reply) == nil && reply.Message != "" {
		err = fmt.Errorf("%w: %s", err, reply.Message)
	}
	return strings.Join(strings.Fields(err.Error()), " ")
}

func OpencodeCreate(ctx context.Context, bin, dir, id string, s Spec) error {
	provider, model, _ := strings.Cut(s.Model, "/")
	var body struct {
		ID       string        `json:"id"`
		Model    opencodeModel `json:"model"`
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
	}
	body.ID, body.Model, body.Location.Directory = id, opencodeModel{provider, model, s.Effort}, dir
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	out, err := Opencode(ctx, bin, dir, "api", "--standalone", "session.create", "-d", string(b))
	if err != nil {
		return fmt.Errorf("creating opencode session %s on %s: %s", id, s.Model, opencodeFailure(out, err))
	}
	var reply struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &reply); err != nil {
		return fmt.Errorf("creating opencode session %s on %s: opencode's answer is not a session: %v", id, s.Model, err)
	}
	if reply.Data.ID != id {
		return fmt.Errorf("creating opencode session %s on %s: opencode answered with session %q", id, s.Model, reply.Data.ID)
	}
	return nil
}

func OpencodeSwitch(ctx context.Context, bin, dir, session string, s Spec) error {
	provider, model, _ := strings.Cut(s.Model, "/")
	b, err := json.Marshal(struct {
		Model opencodeModel `json:"model"`
	}{opencodeModel{provider, model, s.Effort}})
	if err != nil {
		return err
	}
	out, err := Opencode(ctx, bin, dir, "api", "--standalone", "session.switchModel", "--param", "sessionID="+session, "-d", string(b))
	if err != nil {
		return fmt.Errorf("switching opencode session %s to %s: %s", session, s.Model, opencodeFailure(out, err))
	}
	if answer := strings.Join(strings.Fields(string(out)), " "); answer != "" {
		return fmt.Errorf("switching opencode session %s to %s: opencode answered %q, not an empty reply", session, s.Model, answer)
	}
	return nil
}

func OpencodeSessionModel(ctx context.Context, bin, dir, session string) (Spec, error) {
	out, err := Opencode(ctx, bin, dir, "api", "--standalone", "session.get", "--param", "sessionID="+session)
	if err != nil {
		return Spec{}, err
	}
	var reply struct {
		Data struct {
			Model *opencodeModel `json:"model"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &reply); err != nil {
		return Spec{}, err
	}
	if reply.Data.Model == nil || reply.Data.Model.ID == "" {
		return Spec{}, nil
	}
	m := reply.Data.Model
	return Spec{Harness: "opencode", Model: m.Provider + "/" + m.ID, Effort: m.Variant}, nil
}

func OpencodeCreateFor(ctx context.Context, argv []string, dir string, s Spec) error {
	if s.Harness != "opencode" || s.Model == "" {
		return nil
	}
	i := slices.Index(argv, "--session")
	if i < 0 || i+1 >= len(argv) {
		return fmt.Errorf("%w: the opencode command has no --session id", state.ErrInvalid)
	}
	return OpencodeCreate(ctx, argv[0], dir, argv[i+1], s)
}
