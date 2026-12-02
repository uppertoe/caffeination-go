package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	st, err := Open(context.Background(), filepath.Join(t.TempDir(), "caffeine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestFreshDatabaseHasPythonsSchema(t *testing.T) {
	st := openTemp(t)
	for _, table := range []string{"user", "saveddrink", "grouporder", "orderitem", "placename", "round", "rounddrink", "drinkchange"} {
		var n int
		if err := st.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n); err != nil || n != 1 {
			t.Errorf("table %s: %d, %v", table, n, err)
		}
	}
	var idx int
	if err := st.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name LIKE 'ix_%'`).Scan(&idx); err != nil || idx != 9 {
		t.Errorf("%d of the Python app's 9 indexes, %v", idx, err)
	}
}

func TestOpenTwiceChangesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "caffeine.db")
	for i := 0; i < 2; i++ {
		st, err := Open(context.Background(), path)
		if err != nil {
			t.Fatalf("open %d: %v", i+1, err)
		}
		st.Close()
	}
}

// Times and booleans are written as SQLAlchemy writes them, so that the
// Python app can read a database the Go app has written to.
func TestWritesPythonsFormats(t *testing.T) {
	st := openTemp(t)
	when := At(time.Date(2026, 12, 2, 9, 5, 7, 0, time.FixedZone("AEDT", 11*3600)))
	if _, err := st.db.Exec(`INSERT INTO user (id, display_name, created_at, one_off, last_active_at) VALUES (?, ?, ?, ?, ?)`,
		"u1", "Ann", when, true, Time{}); err != nil {
		t.Fatal(err)
	}
	var created, oneOff string
	var last any
	if err := st.db.QueryRow(`SELECT CAST(created_at AS TEXT), CAST(one_off AS TEXT), last_active_at FROM user`).Scan(&created, &oneOff, &last); err != nil {
		t.Fatal(err)
	}
	if created != "2026-12-01 22:05:07.000000" || oneOff != "1" || last != nil {
		t.Fatalf("stored %q, one_off %q, last_active_at %v", created, oneOff, last)
	}
	u, err := ScanUser(st.db.QueryRow(`SELECT ` + UserColumns + ` FROM user`))
	if err != nil {
		t.Fatal(err)
	}
	if !u.CreatedAt.Equal(when.Time) || !u.OneOff || !u.LastActiveAt.IsZero() || u.Name() != "Ann" {
		t.Fatalf("read back %+v", u)
	}
}
