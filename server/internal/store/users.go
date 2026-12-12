package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/newtovaux/planserver/internal/auth"
)

type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	DisplayName  string    `json:"display_name"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
}

func (u User) HasPassword() bool { return u.PasswordHash != "" }

// NormalizeEmail lower-cases and trims; the database also enforces lower case.
func NormalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

const userCols = `id, email, display_name, coalesce(password_hash, ''), created_at`

func scanUser(sc interface{ Scan(...any) error }) (User, error) {
	var u User
	var created string
	if err := sc.Scan(&u.ID, &u.Email, &u.DisplayName, &u.PasswordHash, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	u.CreatedAt = parseTS(created)
	return u, nil
}

// CreateUser adds a user. passwordHash may be empty (a passkey-only account, or one awaiting a reset link).
func (s *Store) CreateUser(ctx context.Context, email, name, passwordHash string) (User, error) {
	id, err := auth.NewID()
	if err != nil {
		return User{}, err
	}
	email = NormalizeEmail(email)
	now := s.now()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO users (id, email, display_name, password_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
			id, email, name, nullable(passwordHash), ts(now)); err != nil {
			if isUnique(err) {
				return ErrExists
			}
			return err
		}
		return s.audit(ctx, tx, id, "", "user.create", nil)
	})
	if err != nil {
		return User{}, err
	}
	return User{ID: id, Email: email, DisplayName: name, PasswordHash: passwordHash, CreatedAt: now}, nil
}

func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(s.db.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, NormalizeEmail(email)))
}

func (s *Store) UserByID(ctx context.Context, id string) (User, error) {
	return scanUser(s.db.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// SetPasswordHash replaces a user's hash (rehash after login, reset, change).
func (s *Store) SetPasswordHash(ctx context.Context, userID, hash string) error {
	res, err := s.db.W.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, nullable(hash), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type PlanRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// OwnedPlans lists the plans a user owns (they block deleting the user).
func (s *Store) OwnedPlans(ctx context.Context, userID string) ([]PlanRef, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, name FROM plans WHERE owner_id = ? ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlanRef
	for rows.Next() {
		var p PlanRef
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// OwnsPlansError is returned by DeleteUser; Plans lists what to transfer or delete first.
type OwnsPlansError struct{ Plans []PlanRef }

func (e *OwnsPlansError) Error() string { return "the user owns plans" }

// DeleteUser removes a user, their sessions, passkeys and access. It refuses while they own plans.
func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, name FROM plans WHERE owner_id = ? ORDER BY created_at, id`, userID)
		if err != nil {
			return err
		}
		var owned []PlanRef
		for rows.Next() {
			var p PlanRef
			if err := rows.Scan(&p.ID, &p.Name); err != nil {
				rows.Close()
				return err
			}
			owned = append(owned, p)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if len(owned) > 0 {
			return &OwnsPlansError{Plans: owned}
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return s.audit(ctx, tx, "", "", "user.delete", map[string]string{"user_id": userID})
	})
}

const ResetTTL = time.Hour

// CreateResetToken issues a single-use token (valid for ResetTTL) for the CLI to print as a link.
func (s *Store) CreateResetToken(ctx context.Context, userID string) (string, error) {
	tok, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO reset_tokens (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
			auth.HashToken(tok), userID, ts(now), ts(now.Add(ResetTTL))); err != nil {
			return err
		}
		return s.audit(ctx, tx, userID, "", "user.reset_issued", nil)
	})
	return tok, err
}
