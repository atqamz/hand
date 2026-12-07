package board

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"unicode/utf8"
)

const (
	window     = 4 << 20
	maxWhole   = 8 << 20
	maxLine    = 256 << 10
	headBytes  = 8 << 10
	chunkLines = 500
)

func textHead(head []byte) bool {
	if bytes.IndexByte(head, 0) >= 0 {
		return false
	}
	for i := 0; i < utf8.UTFMax-1 && len(head) > 0 && !utf8.Valid(head); i++ {
		head = head[:len(head)-1]
	}
	return utf8.Valid(head)
}

type rawLine struct {
	text    []byte
	cut     int
	read    int
	ended   bool
	hasData bool
}

func readLine(br *bufio.Reader, keep []byte) (rawLine, error) {
	l := rawLine{text: keep[:0]}
	for {
		part, err := br.ReadSlice('\n')
		l.read += len(part)
		take := min(len(part), max(maxLine-len(l.text), 0))
		l.text = append(l.text, part[:take]...)
		l.cut += len(part) - take
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err == nil {
			l.ended = true
			if l.cut > 0 {
				l.cut--
			}
			l.text = bytes.TrimSuffix(l.text, []byte("\n"))
		}
		l.hasData = l.read > 0
		l.text = bytes.TrimRight(l.text, "\r")
		return l, err
	}
}

func lineStart(ctx context.Context, f io.ReaderAt, size int64, line int) (int64, bool) {
	buf := make([]byte, 1<<20)
	need := line - 1
	for at := int64(0); need > 0 && at < size; {
		k, _ := f.ReadAt(buf[:min(int64(len(buf)), size-at)], at)
		for i := 0; ; {
			j := bytes.IndexByte(buf[i:k], '\n')
			if j < 0 {
				break
			}
			i += j + 1
			if need--; need == 0 {
				return at + int64(i), at+int64(i) < size
			}
		}
		if at += int64(k); k == 0 || ctx.Err() != nil {
			break
		}
	}
	return 0, line <= 1
}
