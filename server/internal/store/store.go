// Package store is the hand-written SQL layer. Handlers never see SQL.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/newtovaux/planserver/internal/db"
)

var (
	ErrNotFound  = errors.New("not found") // also returned when the caller has no access, so ids cannot be probed
	ErrForbidden = errors.New("forbidden") // the caller can see the plan but may not do this
	ErrExists    = errors.New("already exists")
	ErrExpired   = errors.New("expired or already used")
)

const timeFmt = "2006-01-02T15:04:05Z"

func ts(t time.Time) string { return t.UTC().Format(timeFmt) }

func parseTS(s string) time.Time {
	t, _ := time.Parse(timeFmt, s)
	return t
}

// Options are the timing settings the store needs; Now is replaceable in tests.
type Options struct {
	SessionIdle time.Duration
	SessionMax  time.Duration
	Now         func() time.Time
}

type Store struct {
	db   *db.DB
	opts Options
}

func New(d *db.DB, o Options) *Store {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Store{db: d, opts: o}
}

func (s *Store) now() time.Time { return s.opts.Now().UTC().Truncate(time.Second) }

// Ping checks the database is reachable.
func (s *Store) Ping(ctx context.Context) error { return s.db.Ping(ctx) }

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// tx runs fn in a write transaction on the single write connection.
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (s *Store) audit(ctx context.Context, x execer, userID, planID, action string, detail any) error {
	d := []byte("{}")
	if detail != nil {
		var err error
		if d, err = json.Marshal(detail); err != nil {
			return err
		}
	}
	_, err := x.ExecContext(ctx, `INSERT INTO audit_log (at, user_id, plan_id, action, detail) VALUES (?, ?, ?, ?, ?)`,
		ts(s.now()), nullable(userID), nullable(planID), action, string(d))
	return err
}

// Audit records an event that is not part of a larger transaction (logins, for example).
// Detail must never hold secrets.
func (s *Store) Audit(ctx context.Context, userID, planID, action string, detail any) error {
	return s.audit(ctx, s.db.W, userID, planID, action, detail)
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// AuditDump returns every audit row as text. It exists for tests that check no secret reaches the log.
func (s *Store) AuditDump(ctx context.Context) (string, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT coalesce(user_id,''), coalesce(plan_id,''), action, detail FROM audit_log ORDER BY id`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var u, p, a, d string
		if err := rows.Scan(&u, &p, &a, &d); err != nil {
			return "", err
		}
		b.WriteString(u + " " + p + " " + a + " " + d + "\n")
	}
	return b.String(), rows.Err()
}
