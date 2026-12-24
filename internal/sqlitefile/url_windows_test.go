package sqlitefile

import "testing"

func TestURL(t *testing.T) {
	for path, want := range map[string]string{
		`C:\data\50% of #1.db`:       "file:///C:/data/50%25%20of%20%231.db?mode=ro",
		`\\host\share\data\users.db`: "file:////host/share/data/users.db?mode=ro",
	} {
		if got := URL(path, "mode=ro"); got != want {
			t.Errorf("URL(%q) = %q, want %q", path, got, want)
		}
	}
}
