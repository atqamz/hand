package state

import (
	"database/sql"
	"strconv"
	"strings"
	"testing"
)

func TestAWriteThatFailsIsSaidInPlainWords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, pragma, words string }{
		{"full", "max_page_count", "the disk that holds the database is full"},
		{"read-only", "query_only", "the database is read-only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, _ := openTest(t)
			s.db.SetMaxOpenConns(1)
			value := 1
			if tc.pragma == "max_page_count" {
				if err := s.db.QueryRow(`PRAGMA page_count`).Scan(&value); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.db.Exec("PRAGMA " + tc.pragma + " = " + strconv.Itoa(value)); err != nil {
				t.Fatal(err)
			}
			err := s.tx(t.Context(), func(tx *sql.Tx) error {
				_, err := tx.Exec(`CREATE TABLE filler AS SELECT zeroblob(1000000) AS b`)
				return err
			})
			if err == nil || !strings.Contains(err.Error(), tc.words) {
				t.Fatalf("tx = %v, want %q", err, tc.words)
			}
		})
	}
}
