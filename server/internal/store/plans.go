package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/newtovaux/planserver/internal/auth"
)

type Role string

const (
	RoleOwner Role = "owner"
	RoleEdit  Role = "edit"
	RoleView  Role = "view"
)

func (r Role) CanWrite() bool { return r == RoleOwner || r == RoleEdit }

// ConflictError is returned when a save names a version that is no longer current.
type ConflictError struct {
	Current int
	SavedBy string // display name, empty if that user was deleted
	SavedAt time.Time
}

func (e *ConflictError) Error() string { return "the plan has changed since that version" }

type PlanSummary struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Role      Role      `json:"role"`
	OwnerName string    `json:"owner_name"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	SizeBytes int       `json:"size_bytes"`
}

type VersionInfo struct {
	Version   int       `json:"version"`
	SizeBytes int       `json:"size_bytes"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	CreatedBy string    `json:"created_by,omitempty"` // display name
}

func gz(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// gunzip refuses to expand past limit bytes, so a damaged or hostile row cannot exhaust memory.
func gunzip(b []byte, limit int64) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(out)) > limit {
		return nil, fmt.Errorf("stored blob exceeds %d bytes", limit)
	}
	return out, nil
}

// hardBlobLimit caps decompression of stored rows regardless of the configured save limit,
// which may have been lowered since a larger plan was saved.
const hardBlobLimit = 256 << 20

// roleIn reads the caller's role on a plan inside tx, or ErrNotFound if the plan does not exist or they have no access.
func roleIn(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, planID, userID string) (Role, error) {
	var owner string
	var access sql.NullString
	err := q.QueryRowContext(ctx, `SELECT p.owner_id, a.role FROM plans p LEFT JOIN plan_access a ON a.plan_id = p.id AND a.user_id = ? WHERE p.id = ?`,
		userID, planID).Scan(&owner, &access)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	switch {
	case owner == userID:
		return RoleOwner, nil
	case access.Valid:
		return Role(access.String), nil
	}
	return "", ErrNotFound
}

// PlanRole returns the caller's role, or ErrNotFound (never "forbidden") if they cannot see the plan.
func (s *Store) PlanRole(ctx context.Context, planID, userID string) (Role, error) {
	return roleIn(ctx, s.db.R, planID, userID)
}

// SetAccess grants or changes a non-owner member's role.
func (s *Store) SetAccess(ctx context.Context, planID, userID string, role Role) error {
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO plan_access (plan_id, user_id, role) VALUES (?, ?, ?)
		ON CONFLICT (plan_id, user_id) DO UPDATE SET role = excluded.role`, planID, userID, string(role))
	return err
}

// CreatePlan stores version 1 and makes the caller the owner.
func (s *Store) CreatePlan(ctx context.Context, ownerID, name string, blob []byte, note string) (PlanSummary, error) {
	id, err := auth.NewID()
	if err != nil {
		return PlanSummary{}, err
	}
	packed, err := gz(blob)
	if err != nil {
		return PlanSummary{}, err
	}
	now := s.now()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO plans (id, name, owner_id, current_version, created_at) VALUES (?, ?, ?, 1, ?)`, id, name, ownerID, ts(now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO plan_versions (plan_id, version, blob, size_bytes, note, created_at, created_by) VALUES (?, 1, ?, ?, ?, ?, ?)`,
			id, packed, len(blob), nullable(note), ts(now), ownerID); err != nil {
			return err
		}
		return s.audit(ctx, tx, ownerID, id, "plan.create", map[string]any{"name": name, "size_bytes": len(blob)})
	})
	if err != nil {
		return PlanSummary{}, err
	}
	return s.PlanMeta(ctx, id, ownerID)
}

const summarySQL = `SELECT p.id, p.name,
	CASE WHEN p.owner_id = ?1 THEN 'owner' ELSE a.role END,
	o.display_name, p.current_version, v.created_at, coalesce(c.display_name, ''), p.created_at, v.size_bytes
	FROM plans p
	JOIN users o ON o.id = p.owner_id
	JOIN plan_versions v ON v.plan_id = p.id AND v.version = p.current_version
	LEFT JOIN users c ON c.id = v.created_by
	LEFT JOIN plan_access a ON a.plan_id = p.id AND a.user_id = ?1`

func scanSummary(sc interface{ Scan(...any) error }) (PlanSummary, error) {
	var p PlanSummary
	var role sql.NullString
	var updated, created string
	if err := sc.Scan(&p.ID, &p.Name, &role, &p.OwnerName, &p.Version, &updated, &p.UpdatedBy, &created, &p.SizeBytes); err != nil {
		return PlanSummary{}, err
	}
	if !role.Valid {
		return PlanSummary{}, ErrNotFound
	}
	p.Role, p.UpdatedAt, p.CreatedAt = Role(role.String), parseTS(updated), parseTS(created)
	return p, nil
}

// PlanMeta returns a plan's summary for a user who can see it.
func (s *Store) PlanMeta(ctx context.Context, planID, userID string) (PlanSummary, error) {
	p, err := scanSummary(s.db.R.QueryRowContext(ctx, summarySQL+` WHERE p.id = ?2`, userID, planID))
	if errors.Is(err, sql.ErrNoRows) {
		return PlanSummary{}, ErrNotFound
	}
	return p, err
}

// ListPlans returns every plan the user owns or has been given access to, most recently updated first. No blobs.
func (s *Store) ListPlans(ctx context.Context, userID string) ([]PlanSummary, error) {
	rows, err := s.db.R.QueryContext(ctx, summarySQL+` WHERE p.owner_id = ?1 OR a.user_id IS NOT NULL ORDER BY v.created_at DESC, p.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanSummary{}
	for rows.Next() {
		p, err := scanSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPlan returns the summary and the current blob.
func (s *Store) GetPlan(ctx context.Context, planID, userID string) (PlanSummary, json.RawMessage, error) {
	p, err := s.PlanMeta(ctx, planID, userID)
	if err != nil {
		return PlanSummary{}, nil, err
	}
	blob, err := s.versionBlob(ctx, planID, p.Version)
	return p, blob, err
}

func (s *Store) versionBlob(ctx context.Context, planID string, version int) (json.RawMessage, error) {
	var packed []byte
	err := s.db.R.QueryRowContext(ctx, `SELECT blob FROM plan_versions WHERE plan_id = ? AND version = ?`, planID, version).Scan(&packed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return gunzip(packed, hardBlobLimit)
}

// SaveVersion inserts version expected+1. It fails with *ConflictError if expected is not the current version,
// and ErrForbidden if the caller can only view. Nothing is ever overwritten.
func (s *Store) SaveVersion(ctx context.Context, planID, userID string, expected int, blob []byte, note string) (PlanSummary, error) {
	packed, err := gz(blob)
	if err != nil {
		return PlanSummary{}, err
	}
	now := s.now()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		role, err := roleIn(ctx, tx, planID, userID)
		if err != nil {
			return err
		}
		if !role.CanWrite() {
			return ErrForbidden
		}
		var current int
		if err := tx.QueryRowContext(ctx, `SELECT current_version FROM plans WHERE id = ?`, planID).Scan(&current); err != nil {
			return err
		}
		if current != expected {
			c := &ConflictError{Current: current}
			var by sql.NullString
			var at string
			if err := tx.QueryRowContext(ctx, `SELECT u.display_name, v.created_at FROM plan_versions v LEFT JOIN users u ON u.id = v.created_by WHERE v.plan_id = ? AND v.version = ?`,
				planID, current).Scan(&by, &at); err == nil {
				c.SavedBy, c.SavedAt = by.String, parseTS(at)
			}
			return c
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO plan_versions (plan_id, version, blob, size_bytes, note, created_at, created_by) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			planID, current+1, packed, len(blob), nullable(note), ts(now), userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE plans SET current_version = ? WHERE id = ?`, current+1, planID); err != nil {
			return err
		}
		return s.audit(ctx, tx, userID, planID, "plan.save", map[string]any{"version": current + 1, "size_bytes": len(blob)})
	})
	if err != nil {
		return PlanSummary{}, err
	}
	return s.PlanMeta(ctx, planID, userID)
}

// ListVersions returns version metadata, newest first.
func (s *Store) ListVersions(ctx context.Context, planID, userID string) ([]VersionInfo, error) {
	if _, err := s.PlanRole(ctx, planID, userID); err != nil {
		return nil, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT v.version, v.size_bytes, coalesce(v.note, ''), v.created_at, coalesce(u.display_name, '')
		FROM plan_versions v LEFT JOIN users u ON u.id = v.created_by WHERE v.plan_id = ? ORDER BY v.version DESC`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VersionInfo{}
	for rows.Next() {
		var v VersionInfo
		var at string
		if err := rows.Scan(&v.Version, &v.SizeBytes, &v.Note, &at, &v.CreatedBy); err != nil {
			return nil, err
		}
		v.CreatedAt = parseTS(at)
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetVersion returns one version's metadata and blob.
func (s *Store) GetVersion(ctx context.Context, planID, userID string, version int) (VersionInfo, json.RawMessage, error) {
	if _, err := s.PlanRole(ctx, planID, userID); err != nil {
		return VersionInfo{}, nil, err
	}
	var v VersionInfo
	var at string
	var packed []byte
	err := s.db.R.QueryRowContext(ctx, `SELECT v.version, v.size_bytes, coalesce(v.note, ''), v.created_at, coalesce(u.display_name, ''), v.blob
		FROM plan_versions v LEFT JOIN users u ON u.id = v.created_by WHERE v.plan_id = ? AND v.version = ?`, planID, version).
		Scan(&v.Version, &v.SizeBytes, &v.Note, &at, &v.CreatedBy, &packed)
	if errors.Is(err, sql.ErrNoRows) {
		return VersionInfo{}, nil, ErrNotFound
	}
	if err != nil {
		return VersionInfo{}, nil, err
	}
	v.CreatedAt = parseTS(at)
	blob, err := gunzip(packed, hardBlobLimit)
	return v, blob, err
}

// RenamePlan changes a plan's name. Owners and editors may; a viewer gets ErrForbidden and a stranger ErrNotFound.
// The name is metadata: it creates no version and needs no If-Match.
func (s *Store) RenamePlan(ctx context.Context, planID, userID, name string) (PlanSummary, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		role, err := roleIn(ctx, tx, planID, userID)
		if err != nil {
			return err
		}
		if !role.CanWrite() {
			return ErrForbidden
		}
		var old string
		if err := tx.QueryRowContext(ctx, `SELECT name FROM plans WHERE id = ?`, planID).Scan(&old); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE plans SET name = ? WHERE id = ?`, name, planID); err != nil {
			return err
		}
		return s.audit(ctx, tx, userID, planID, "plan.rename", map[string]string{"from": old, "to": name})
	})
	if err != nil {
		return PlanSummary{}, err
	}
	return s.PlanMeta(ctx, planID, userID)
}
