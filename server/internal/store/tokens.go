package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/newtovaux/planserver/internal/auth"
)

// TokenPrefix marks API tokens so they are recognisable (and so a pasted session cookie is refused early).
const TokenPrefix = "pp_"

const tokenUsedThrottle = time.Minute

type APIToken struct {
	ID         string
	Name       string
	CreatedAt  time.Time
	ExpiresAt  time.Time // zero: never
	LastUsedAt time.Time // zero: never
	Revoked    bool
}

// CreateAPIToken issues a token for a user and returns its id and the raw token, which is never shown again.
// A ttl of zero means it does not expire.
func (s *Store) CreateAPIToken(ctx context.Context, userID, name string, ttl time.Duration) (id, token string, err error) {
	raw, err := auth.NewToken()
	if err != nil {
		return "", "", err
	}
	if id, err = auth.NewID(); err != nil {
		return "", "", err
	}
	token = TokenPrefix + raw
	now := s.now()
	var expires any
	if ttl > 0 {
		expires = ts(now.Add(ttl))
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO api_tokens (id, user_id, token_hash, name, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
			id, userID, auth.HashToken(token), name, ts(now), expires); err != nil {
			return err
		}
		return s.audit(ctx, tx, userID, "", "token.create", map[string]string{"token_id": id, "name": name})
	})
	return id, token, err
}

// LookupAPIToken returns the user a live token belongs to, or ErrNotFound for an unknown, revoked or expired one.
func (s *Store) LookupAPIToken(ctx context.Context, token string) (User, error) {
	if !strings.HasPrefix(token, TokenPrefix) {
		return User{}, ErrNotFound
	}
	h := auth.HashToken(token)
	var (
		u                   User
		ucreated            string
		expires, used, revk sql.NullString
	)
	err := s.db.R.QueryRowContext(ctx, `SELECT u.id, u.email, u.display_name, coalesce(u.password_hash, ''), u.created_at, t.expires_at, t.last_used_at, t.revoked_at
		FROM api_tokens t JOIN users u ON u.id = t.user_id WHERE t.token_hash = ?`, h).
		Scan(&u.ID, &u.Email, &u.DisplayName, &u.PasswordHash, &ucreated, &expires, &used, &revk)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	u.CreatedAt = parseTS(ucreated)
	now := s.now()
	if revk.Valid || (expires.Valid && !now.Before(parseTS(expires.String))) {
		return User{}, ErrNotFound
	}
	if !used.Valid || now.Sub(parseTS(used.String)) >= tokenUsedThrottle {
		if _, err := s.db.W.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE token_hash = ?`, ts(now), h); err != nil {
			return User{}, err
		}
	}
	return u, nil
}

// ListAPITokens returns a user's tokens, newest first. The token values themselves are not recoverable.
func (s *Store) ListAPITokens(ctx context.Context, userID string) ([]APIToken, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, name, created_at, expires_at, last_used_at, revoked_at FROM api_tokens WHERE user_id = ? ORDER BY created_at DESC, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIToken
	for rows.Next() {
		var t APIToken
		var created string
		var expires, used, revk sql.NullString
		if err := rows.Scan(&t.ID, &t.Name, &created, &expires, &used, &revk); err != nil {
			return nil, err
		}
		t.CreatedAt = parseTS(created)
		if expires.Valid {
			t.ExpiresAt = parseTS(expires.String)
		}
		if used.Valid {
			t.LastUsedAt = parseTS(used.String)
		}
		t.Revoked = revk.Valid
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeAPIToken ends a token for good. Revoking twice is not an error.
func (s *Store) RevokeAPIToken(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var user string
		if err := tx.QueryRowContext(ctx, `SELECT user_id FROM api_tokens WHERE id = ?`, id).Scan(&user); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE api_tokens SET revoked_at = coalesce(revoked_at, ?) WHERE id = ?`, ts(s.now()), id); err != nil {
			return err
		}
		return s.audit(ctx, tx, user, "", "token.revoke", map[string]string{"token_id": id})
	})
}
