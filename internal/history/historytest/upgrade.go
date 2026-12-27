// Package historytest prepares databases for tests outside of history.
package historytest

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

// BeforeSojuMarks takes a closed database back to before blabbrr saved how far
// it is caught up with soju. The next history.Open upgrades it again.
func BeforeSojuMarks(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), `DROP TABLE soju_marks; DELETE FROM migrations WHERE script='044_soju_marks.sql'`); err != nil {
		t.Fatal(err)
	}
}
