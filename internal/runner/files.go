package runner

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transfer"
)

const fileRetry = 30 * time.Second

type FileState struct {
	State   string `json:"state"`
	Have    int64  `json:"have"`
	Why     string `json:"why,omitempty"`
	Damaged bool   `json:"damaged,omitempty"`
}

func (l session) sendFiles(ctx context.Context) {
	said := ""
	for {
		err := l.sendWaiting(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			said = ""
		} else if text := err.Error(); text != said {
			said = text
			l.a.Log(fmt.Sprintf("a file could not be sent: %v; trying again", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-l.sent:
		case <-time.After(fileRetry):
		}
	}
}

func (l session) sendWaiting(ctx context.Context) error {
	files, err := l.a.Work.Files(ctx)
	if err != nil {
		return err
	}
	type content struct {
		attempt int64
		sum     string
	}
	done := map[content]bool{}
	var failed error
	for _, f := range files {
		key := content{f.Attempt, f.SHA256}
		if done[key] {
			continue
		}
		done[key] = true
		why, err := l.sendFile(ctx, f)
		if err == nil {
			err = l.a.Work.SettleFile(ctx, f, why)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			failed = cmp.Or(failed, err)
			continue
		}
		if why == "" {
			l.a.Log(fmt.Sprintf("the host has the file %s of %s", f.Source, state.ReportRef(f.Report)))
		} else {
			l.a.Log(fmt.Sprintf("the file %s of %s stays here: %s", f.Source, state.ReportRef(f.Report), why))
		}
	}
	return failed
}

func (l session) sendFile(ctx context.Context, f state.ReportFile) (why string, err error) {
	kept, err := l.a.Work.OpenFile(f)
	gone := ""
	switch {
	case errors.Is(err, transfer.ErrRefused):
		gone = "missing"
	case err != nil:
		return "", err
	default:
		defer kept.Close()
	}
	var offset int64
	var piece []byte
	for damaged := 0; ; {
		at, err := l.filePiece(ctx, f, offset, gone, piece)
		switch {
		case errors.Is(err, state.ErrNotFound):
			return "the host has no report that names it", nil
		case err != nil:
			return "", err
		case at.State == state.FileArrived:
			return "", nil
		case at.State == state.FileLeftOut:
			return at.Why, nil
		case at.Damaged:
			if damaged++; damaged > 1 {
				gone, piece = "damaged", nil
				continue
			}
		case gone != "" || len(piece) > 0 && at.Have <= offset:
			return "", errors.New("the host did not keep a piece of it")
		}
		offset = at.Have
		piece = make([]byte, min(transfer.Piece, max(f.Size-offset, 0)))
		n, err := kept.ReadAt(piece, offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		if piece = piece[:n]; n == 0 {
			gone = "missing"
		}
	}
}

type heldStart struct {
	event
	id     string
	cancel context.CancelFunc
	done   chan struct{}
}

type fetchedFiles struct {
	attempt int64
	id, why string
}

func attachedTo(e event) (id string, attempt int64, files []AttachedFile) {
	var o struct {
		ID    string     `json:"id"`
		Kind  string     `json:"kind"`
		Body  StartOrder `json:"body"`
		AgeMS int64      `json:"age_ms"`
	}
	if json.Unmarshal(e.data, &o) != nil {
		return "", 0, nil
	}
	switch {
	case o.Kind == "attempt.start" && time.Duration(o.AgeMS)*time.Millisecond <= OrderExpiry:
		return o.ID, o.Body.Attempt, o.Body.Files
	case o.Kind == "attempt.stop":
		return o.ID, o.Body.Attempt, nil
	}
	return "", 0, nil
}

func (l session) fetchFiles(ctx context.Context, order string, attempt int64, files []AttachedFile) (why string) {
	for i, f := range files {
		if err := l.fetchFile(ctx, order, attempt, i+1, f); err != nil {
			return fmt.Sprintf("the attached file %s did not arrive: %v", f.Name, err)
		}
	}
	return ""
}

func (l session) fetchFile(ctx context.Context, order string, attempt int64, n int, f AttachedFile) error {
	var at int64
	var piece []byte
	for damaged := 0; ; {
		have, err := l.a.Work.KeepAttached(attempt, f, at, piece)
		switch {
		case errors.Is(err, transfer.ErrDamaged) && damaged == 0:
			damaged, at, piece = 1, 0, nil
			continue
		case err != nil:
			return err
		case have >= f.Size:
			return nil
		}
		at = have
		if piece, err = l.attachedPiece(ctx, order, n, at); err != nil {
			return err
		}
	}
}

func (l session) attachedPiece(ctx context.Context, order string, n int, offset int64) ([]byte, error) {
	said := false
	for {
		status, _, raw, err := l.call(ctx, http.MethodGet, fmt.Sprintf("orders/%s/files/%d?offset=%d", order, n, offset), "", nil)
		switch {
		case err == nil && status == http.StatusOK && len(raw) > 0:
			return raw, nil
		case err == nil && slices.Contains([]int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusGone}, status):
			return nil, refused(status, raw)
		case err == nil:
			err = refused(status, raw)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !said {
			said = true
			l.a.Log(fmt.Sprintf("an attached file of order %s could not be fetched: %v; trying again", order, err))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(ReportRetry):
		}
	}
}

func (l session) filePiece(ctx context.Context, f state.ReportFile, offset int64, gone string, piece []byte) (FileState, error) {
	q := url.Values{"attempt": {state.AttemptRef(f.Attempt)}, "sha256": {f.SHA256}, "offset": {strconv.FormatInt(offset, 10)}}
	if gone != "" {
		q.Set("gone", gone)
	}
	status, _, raw, err := l.post(ctx, "file?"+q.Encode(), "application/octet-stream", piece)
	if err != nil {
		return FileState{}, err
	}
	if status == http.StatusNotFound {
		return FileState{}, state.ErrNotFound
	}
	if status != http.StatusOK {
		return FileState{}, refused(status, raw)
	}
	var ans struct{ Data FileState }
	if err := json.Unmarshal(raw, &ans); err != nil {
		return FileState{}, errors.New("the host's answer to a file cannot be read")
	}
	return ans.Data, nil
}
