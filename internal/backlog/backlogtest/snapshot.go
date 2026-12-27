package backlogtest

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	_ "modernc.org/sqlite"
)

func openSQLite(path string) (*sql.DB, error) {
	return sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)")
}

func SQLite(t *testing.T, sqlText string) string {
	t.Helper()
	name := "history #1?.sqlite"
	if runtime.GOOS == "windows" {
		name = "history #1.sqlite"
	}
	path := filepath.Join(t.TempDir(), name)
	db, err := openSQLite(filepath.Join(filepath.Dir(path), "temp.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), sqlText); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(filepath.Dir(path), "temp.sqlite"), path); err != nil {
		t.Fatal(err)
	}
	return path
}

// Alter runs SQL on a database that something else has open.
func Alter(t *testing.T, path, sqlText string) {
	t.Helper()
	db, err := openSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), sqlText); err != nil {
		t.Fatal(err)
	}
}
