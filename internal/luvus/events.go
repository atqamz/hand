package luvus

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"
)

const maxEvent = 1 << 20

type Event struct {
	Event    string          `json:"event"`
	Sequence int64           `json:"sequence"`
	Data     json.RawMessage `json:"data"`
}

type Stream struct {
	Sequence int64
	conn     net.Conn
	lines    *bufio.Reader
}

func (c Client) Subscribe(ctx context.Context) (*Stream, error) {
	return c.stream(ctx, "events.subscribe", struct{}{})
}

func (c Client) stream(ctx context.Context, method string, params any) (*Stream, error) {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := c.dial(dialCtx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	s, err := subscribe(conn, timeout, method, params)
	if err != nil {
		stop()
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}

func subscribe(conn net.Conn, timeout time.Duration, method string, params any) (*Stream, error) {
	req, err := json.Marshal(map[string]any{"id": "hand-" + strconv.FormatUint(requests.Add(1), 10), "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return nil, err
	}
	lines := bufio.NewReaderSize(conn, maxEvent)
	line, err := lines.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return nil, fmt.Errorf("luvus %s: ack exceeds %d bytes", method, maxEvent)
	}
	if err != nil {
		return nil, fmt.Errorf("luvus %s: no ack: %w", method, err)
	}
	var resp struct {
		Result struct {
			Sequence int64 `json:"sequence"`
		} `json:"result"`
		Error *Error `json:"error"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, fmt.Errorf("luvus %s: bad ack: %w", method, err)
	}
	if resp.Error != nil {
		return nil, resp.Error
	}
	_ = conn.SetDeadline(time.Time{})
	return &Stream{Sequence: resp.Result.Sequence, conn: conn, lines: lines}, nil
}

func (s *Stream) Next() (Event, error) {
	line, err := s.lines.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return Event{}, fmt.Errorf("luvus event exceeds %d bytes", maxEvent)
	}
	if err != nil {
		return Event{}, err
	}
	var e Event
	if err := json.Unmarshal(line, &e); err != nil {
		return Event{}, fmt.Errorf("luvus event: %w", err)
	}
	return e, nil
}

func (s *Stream) Close() error { return s.conn.Close() }
