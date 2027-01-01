package luvus_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
)

var typedTerminal = luvus.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "p1", Root: luvus.Root{PID: 7, StartMarker: "m"}}

func TestATerminalIsWatchedUntilItsProgramEnds(t *testing.T) {
	srv := fakeuhp.Start(t, sock(t))
	opened := make(chan struct{}, 4)
	srv.Handle("terminal.backend.observe", func(json.RawMessage) (any, error) {
		opened <- struct{}{}
		return map[string]any{"type": "terminal_observe_started"}, nil
	})
	frames, err := luvus.Client{Socket: srv.Socket}.Observe(t.Context(), typedTerminal)
	if err != nil {
		t.Fatal(err)
	}
	defer frames.Close()
	<-opened
	type seen struct {
		frame luvus.Frame
		err   error
	}
	next := make(chan seen)
	go func() {
		for {
			f, err := frames.Next()
			next <- seen{f, err}
			if err != nil {
				return
			}
		}
	}()
	srv.Publish("terminal.frame", map[string]any{"text": "one\ntwo", "cursor": map[string]any{"offset": 7, "padding_cells": 2}})
	if got := <-next; got.err != nil || got.frame.Text != "one\ntwo" || got.frame.Cursor == nil || *got.frame.Cursor != (luvus.Cursor{Offset: 7, Padding: 2}) {
		t.Fatalf("the first frame = %+v", got)
	}
	srv.Publish("terminal.resync_required", map[string]any{})
	<-opened
	again := time.NewTicker(5 * time.Millisecond)
	defer again.Stop()
	for got := (seen{}); got.frame.Text == ""; {
		select {
		case got = <-next:
			if got.err != nil || got.frame.Text != "after" || got.frame.Cursor != nil {
				t.Fatalf("the frame after a lost place = %+v", got)
			}
		case <-again.C:
			srv.Publish("terminal.frame", map[string]any{"text": "after"})
		}
	}
	srv.Publish("terminal.exited", map[string]any{"detail": map[string]any{"exit_code": 3}})
	for {
		got := <-next
		if got.err == nil {
			continue
		}
		var exit luvus.Exit
		if !errors.As(got.err, &exit) || exit.Code == nil || *exit.Code != 3 {
			t.Fatalf("the end = %v", got.err)
		}
		return
	}
}

func TestInputGoesToTheNamedTerminal(t *testing.T) {
	srv := fakeuhp.Start(t, sock(t))
	c := luvus.Client{Socket: srv.Socket}
	const at = `"server_generation":"gen-1","terminal_id":"t1","pane_id":"p1","expected_root":{"pid":7,"start_marker":"m"}`
	for _, in := range []struct {
		method string
		send   func(context.Context) error
		want   string
	}{
		{"type_literal", func(ctx context.Context) error { return c.Type(ctx, typedTerminal, "a\x03") }, `{` + at + `,"text":"a\u0003"}`},
		{"paste_text", func(ctx context.Context) error { return c.Paste(ctx, typedTerminal, "x\ny") }, `{` + at + `,"text":"x\ny"}`},
		{"send_key", func(ctx context.Context) error { return c.Key(ctx, typedTerminal, "enter") }, `{` + at + `,"key":"enter"}`},
	} {
		method := "terminal.backend." + in.method
		srv.Handle(method, func(json.RawMessage) (any, error) { return map[string]any{}, nil })
		if err := in.send(t.Context()); err != nil {
			t.Fatalf("%s: %v", in.method, err)
		}
		if got := srv.Calls(method); len(got) != 1 || string(got[0]) != in.want {
			t.Errorf("%s sent %s, want %s", in.method, got, in.want)
		}
	}
}
