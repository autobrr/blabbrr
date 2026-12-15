package backlogtest

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func SQLite(t *testing.T, sqlText string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "history #1?.sqlite")
	db, err := sql.Open("sqlite", "file:"+filepath.Join(filepath.Dir(path), "temp.sqlite"))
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
