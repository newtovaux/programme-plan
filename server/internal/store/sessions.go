package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/newtovaux/planserver/internal/auth"
)

// lastSeenThrottle bounds how often a busy session writes to the database.
const lastSeenThrottle = time.Minute

type Session struct {
	CreatedAt time.Time
	ExpiresAt time.Time
}

// CreateSession starts a session and returns the raw token (shown once; only its hash is stored).
func (s *Store) CreateSession(ctx context.Context, userID string) (string, Session, error) {
	tok, err := auth.NewToken()
	if err != nil {
		return "", Session{}, err
	}
	now := s.now()
	sess := Session{CreatedAt: now, ExpiresAt: now.Add(s.opts.SessionMax)}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		auth.HashToken(tok), userID, ts(now), ts(now), ts(sess.ExpiresAt))
	return tok, sess, err
}

// LookupSession returns the user for a token, enforcing the idle and absolute timeouts.
// An expired session is deleted. The sliding idle timer is refreshed at most once a minute.
func (s *Store) LookupSession(ctx context.Context, token string) (User, Session, error) {
	h := auth.HashToken(token)
	var (
		u                     User
		created, seen, expiry string
	)
	row := s.db.R.QueryRowContext(ctx, `SELECT u.id, u.email, u.display_name, coalesce(u.password_hash, ''), u.created_at, s.created_at, s.last_seen_at, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, h)
	var ucreated string
	if err := row.Scan(&u.ID, &u.Email, &u.DisplayName, &u.PasswordHash, &ucreated, &created, &seen, &expiry); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, Session{}, ErrNotFound
		}
		return User{}, Session{}, err
	}
	u.CreatedAt = parseTS(ucreated)
	now := s.now()
	sess := Session{CreatedAt: parseTS(created), ExpiresAt: parseTS(expiry)}
	if !now.Before(sess.ExpiresAt) || now.Sub(parseTS(seen)) >= s.opts.SessionIdle {
		s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, h)
		return User{}, Session{}, ErrNotFound
	}
	if now.Sub(parseTS(seen)) >= lastSeenThrottle {
		if _, err := s.db.W.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?`, ts(now), h); err != nil {
			return User{}, Session{}, err
		}
	}
	return u, sess, nil
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, auth.HashToken(token))
	return err
}
