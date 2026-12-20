package state

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestAlertEventsCatchUpWithinTheWindowOnceAndKeepTheCursor(t *testing.T) {
	s, now := alertStore(t)
	ctx := context.Background()
	seedProject(t, s)
	task, err := s.AddTask(ctx, "hand", "task", "")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(q string) {
		if _, err := s.Ask(ctx, task.ID, q); err != nil {
			t.Fatal(err)
		}
	}
	ask("too old?")
	*now = now.Add(25 * time.Hour)
	ask("kept?")
	ask("skipped?")
	events, err := s.AlertEventsAfterCursor(ctx, 10)
	if err != nil || len(events) != 2 || events[0].Detail != "d2" || events[1].Detail != "d3" {
		t.Fatalf("events = %+v, %v", events, err)
	}
	for i := range 2 {
		inserted, err := s.RecordEventAlert(ctx, events[0].Seq, events[0].Kind, "d2", "t1 decision: kept?", "")
		if err != nil || inserted != (i == 0) {
			t.Fatalf("round %d: inserted = %v, %v", i, inserted, err)
		}
	}
	if err := s.SkipAlertEvent(ctx, events[1].Seq); err != nil {
		t.Fatal(err)
	}
	if events, err = s.AlertEventsAfterCursor(ctx, 10); err != nil || len(events) != 0 {
		t.Fatalf("events after the cursor = %+v, %v", events, err)
	}
	if alerts, err := s.Alerts(ctx); err != nil || len(alerts) != 1 || alerts[0].Ref != "d2" || alerts[0].TaskID != task.ID {
		t.Fatalf("alerts = %+v, %v", alerts, err)
	}
	for range 2 {
		if err := s.RecordAlert(ctx, "attempt.failed", "a1", "a1 failed", ""); err != nil {
			t.Fatal(err)
		}
	}
	if alerts, err := s.Alerts(ctx); err != nil || len(alerts) != 3 {
		t.Fatalf("alerts without an event = %+v, %v", alerts, err)
	}
}

func TestAVersion32DatabaseMigratesToEventAlerts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := append([]string{schema}, migrations[:4]...)
	stmts = append(stmts,
		`PRAGMA user_version = 32`,
		`INSERT INTO event(at, kind, detail) VALUES ('2026-09-25T00:00:00Z', 'decision.asked', 'd1'), ('2026-09-25T00:00:01Z', 'decision.asked', 'd2')`,
		`INSERT INTO alert(at, kind, ref, text, link) VALUES ('2026-09-25T00:00:02Z', 'decision.asked', 'd1', 'old', '')`)
	for _, m := range stmts {
		if _, err := db.Exec(m); err != nil {
			t.Fatalf("%.60s: %v", m, err)
		}
	}
	if _, err := db.Exec(`SELECT event_seq FROM alert`); err == nil {
		t.Fatal("a v32 alert has an event_seq column")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for range 2 {
		s, err := Open(path, func() time.Time { return fixed })
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != SchemaVersion {
			t.Fatalf("user_version = %d, %v", v, err)
		}
		if events, err := s.AlertEventsAfterCursor(ctx, 10); err != nil || len(events) != 0 {
			t.Fatalf("migrated cursor offers %+v, %v", events, err)
		}
		if alerts, err := s.Alerts(ctx); err != nil || len(alerts) != 1 || alerts[0].Text != "old" {
			t.Fatalf("alerts = %+v, %v", alerts, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
