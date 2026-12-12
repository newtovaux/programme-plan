package db

import (
	"context"
	"path/filepath"
	"testing"
)

func open(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestPragmasAndMigrate(t *testing.T) {
	ctx := context.Background()
	d := open(t)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx); err != nil { // idempotent
		t.Fatal(err)
	}
	for _, c := range []struct {
		pragma string
		want   any
	}{{"foreign_keys", int64(1)}, {"journal_mode", "wal"}, {"busy_timeout", int64(5000)}, {"synchronous", int64(1)}, {"auto_vacuum", int64(2)}} {
		var got any
		if err := d.W.QueryRowContext(ctx, "PRAGMA "+c.pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("write conn PRAGMA %s = %v, want %v", c.pragma, got, c.want)
		}
		if err := d.R.QueryRowContext(ctx, "PRAGMA "+c.pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("read conn PRAGMA %s = %v, want %v", c.pragma, got, c.want)
		}
	}
	// Every embedded migration is recorded exactly once, however many times Migrate runs.
	entries, _ := migrationFS.ReadDir("migrations")
	var n int
	if err := d.R.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil || n != len(entries) || n < 2 {
		t.Errorf("schema_migrations rows = %d (want %d), err %v", n, len(entries), err)
	}
}

func TestReaderCannotWrite(t *testing.T) {
	d := open(t)
	if err := d.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.R.Exec(`INSERT INTO users (id,email,display_name,created_at) VALUES ('x','x@x','x','x')`); err == nil {
		t.Error("the read pool accepted a write")
	}
}
