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
