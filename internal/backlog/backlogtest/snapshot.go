package backlogtest

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	_ "modernc.org/sqlite"
)

func SQLite(t *testing.T, sqlText string) string {
	t.Helper()
	name := "history #1?.sqlite"
	if runtime.GOOS == "windows" {
		name = "history #1.sqlite"
	}
	path := filepath.Join(t.TempDir(), name)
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

func Backup(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	backup := filepath.Join(t.TempDir(), "backup.db")
	if _, err := db.ExecContext(t.Context(), "VACUUM INTO ?", backup); err != nil {
		t.Fatal(err)
	}
	return backup
}
