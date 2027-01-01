package luvus

import (
	"context"
	"encoding/json"
	"fmt"
)

var Typed = []string{
	"terminal.backend.observe",
	"terminal.backend.type_literal",
	"terminal.backend.paste_text",
	"terminal.backend.send_key",
}

type Frame struct {
	Text   string  `json:"text"`
	Cursor *Cursor `json:"cursor"`
}

type Cursor struct {
	Offset  int `json:"offset"`
	Padding int `json:"padding_cells"`
}

type Exit struct{ Code *int }

func (e Exit) Error() string {
	if e.Code == nil {
		return "the program was ended"
	}
	return fmt.Sprintf("the program ended with exit status %d", *e.Code)
}

type Frames struct {
	*Stream
	open func() (*Stream, error)
}

func (c Client) Observe(ctx context.Context, t Terminal) (*Frames, error) {
	open := func() (*Stream, error) {
		return c.stream(ctx, "terminal.backend.observe", struct {
			locator
			Cursor bool `json:"cursor"`
		}{t.locator(), true})
	}
	s, err := open()
	if err != nil {
		return nil, err
	}
	return &Frames{s, open}, nil
}

func (f *Frames) Next() (Frame, error) {
	for {
		e, err := f.Stream.Next()
		if err != nil {
			return Frame{}, err
		}
		switch e.Event {
		case "terminal.frame":
			var out Frame
			err := json.Unmarshal(e.Data, &out)
			return out, err
		case "terminal.exited", "terminal.closed":
			var end struct {
				Detail struct {
					ExitCode *int `json:"exit_code"`
				} `json:"detail"`
			}
			_ = json.Unmarshal(e.Data, &end)
			return Frame{}, Exit{end.Detail.ExitCode}
		case "terminal.resync_required":
			_ = f.Close()
			if f.Stream, err = f.open(); err != nil {
				return Frame{}, err
			}
		}
	}
}

func (c Client) Type(ctx context.Context, t Terminal, text string) error {
	return c.typed(ctx, "type_literal", t, text, "")
}

func (c Client) Paste(ctx context.Context, t Terminal, text string) error {
	return c.typed(ctx, "paste_text", t, text, "")
}

func (c Client) Key(ctx context.Context, t Terminal, key string) error {
	return c.typed(ctx, "send_key", t, "", key)
}

func (c Client) typed(ctx context.Context, method string, t Terminal, text, key string) error {
	return c.Call(ctx, "terminal.backend."+method, struct {
		locator
		Text string `json:"text,omitempty"`
		Key  string `json:"key,omitempty"`
	}{t.locator(), text, key}, nil)
}
