package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newtovaux/planserver/internal/db"
)

// clock is a settable time source.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)}
	return New(d, Options{SessionIdle: 24 * time.Hour, SessionMax: 72 * time.Hour, Now: c.Now}), c
}

func mkUser(t *testing.T, s *Store, email string) User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), email, strings.Split(email, "@")[0], "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUsers(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	u, err := s.CreateUser(ctx, "  Ann@Example.COM ", "Ann", "hash")
	if err != nil || u.Email != "ann@example.com" {
		t.Fatalf("%+v %v", u, err)
	}
	if _, err := s.CreateUser(ctx, "ANN@example.com", "Dup", ""); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate email (different case): err = %v, want ErrExists", err)
	}
	got, err := s.UserByEmail(ctx, "ann@EXAMPLE.com")
	if err != nil || got.ID != u.ID || !got.HasPassword() {
		t.Errorf("lookup: %+v %v", got, err)
	}
	if _, err := s.UserByEmail(ctx, "nobody@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	if err := s.SetPasswordHash(ctx, u.ID, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.UserByID(ctx, u.ID); got.HasPassword() {
		t.Error("password hash was not cleared")
	}
	if err := s.SetPasswordHash(ctx, "missing", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestDeleteUserRefusedWhileOwningPlans(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	u := mkUser(t, s, "owner@example.com")
	p, err := s.CreatePlan(ctx, u.ID, "Plan A", []byte(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	var oe *OwnsPlansError
	if err := s.DeleteUser(ctx, u.ID); !errors.As(err, &oe) || len(oe.Plans) != 1 || oe.Plans[0].ID != p.ID {
		t.Fatalf("err = %v", err)
	}
	other := mkUser(t, s, "other@example.com")
	if err := s.DeleteUser(ctx, other.ID); err != nil {
		t.Errorf("deleting a user with no plans: %v", err)
	}
	if err := s.DeleteUser(ctx, other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: %v", err)
	}
}

func TestSessions(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		advance []time.Duration // lookups happen after each step; the last one is checked
		valid   bool
	}{
		{"fresh", []time.Duration{time.Minute}, true},
		{"just inside idle", []time.Duration{23 * time.Hour}, true},
		{"idle expired", []time.Duration{25 * time.Hour}, false},
		{"activity keeps it alive past idle", []time.Duration{20 * time.Hour, 20 * time.Hour, 20 * time.Hour}, true},
		{"absolute lifetime wins over activity", []time.Duration{20 * time.Hour, 20 * time.Hour, 20 * time.Hour, 20 * time.Hour}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, c := newStore(t)
			u := mkUser(t, s, "a@example.com")
			tok, sess, err := s.CreateSession(ctx, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			if want := c.Now().Add(72 * time.Hour); !sess.ExpiresAt.Equal(want) {
				t.Errorf("expires %v, want %v", sess.ExpiresAt, want)
			}
			var err2 error
			for _, d := range tc.advance {
				c.Add(d)
				_, _, err2 = s.LookupSession(ctx, tok)
				if err2 != nil {
					break
				}
			}
			if (err2 == nil) != tc.valid {
				t.Errorf("valid = %v, want %v (err %v)", err2 == nil, tc.valid, err2)
			}
			if !tc.valid {
				if _, _, err := s.LookupSession(ctx, tok); !errors.Is(err, ErrNotFound) {
					t.Error("an expired session still resolves")
				}
			}
		})
	}
}

func TestSessionTokenIsStoredHashed(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	u := mkUser(t, s, "a@example.com")
	tok, _, _ := s.CreateSession(ctx, u.ID)
	var n int
	if err := s.db.R.QueryRow(`SELECT count(*) FROM sessions WHERE token_hash = CAST(? AS BLOB)`, tok).Scan(&n); err != nil || n != 0 {
		t.Errorf("the raw token is in the sessions table (n=%d, err=%v)", n, err)
	}
	if _, _, err := s.LookupSession(ctx, "not-a-token"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	if err := s.DeleteSession(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.LookupSession(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Error("session survived logout")
	}
}

func TestLastSeenIsThrottled(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	u := mkUser(t, s, "a@example.com")
	tok, _, _ := s.CreateSession(ctx, u.ID)
	seen := func() string {
		var v string
		s.db.R.QueryRow(`SELECT last_seen_at FROM sessions`).Scan(&v)
		return v
	}
	first := seen()
	c.Add(30 * time.Second)
	s.LookupSession(ctx, tok)
	if seen() != first {
		t.Error("last_seen_at written again within the throttle window")
	}
	c.Add(31 * time.Second)
	s.LookupSession(ctx, tok)
	if seen() == first {
		t.Error("last_seen_at never advances")
	}
}

func TestPlanVersioning(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	ann, bob := mkUser(t, s, "ann@example.com"), mkUser(t, s, "bob@example.com")
	p, err := s.CreatePlan(ctx, ann.ID, "Alpha", []byte(`{"v":1}`), "first")
	if err != nil || p.Version != 1 || p.Role != RoleOwner || p.OwnerName != "ann" {
		t.Fatalf("%+v %v", p, err)
	}
	if len(p.ID) != 22 {
		t.Errorf("plan id %q is not a 128-bit random id", p.ID)
	}

	c.Add(time.Minute)
	if _, err := s.SaveVersion(ctx, p.ID, ann.ID, 1, []byte(`{"v":2}`), ""); err != nil {
		t.Fatal(err)
	}

	// Stale version: conflict carries the current version and who saved it.
	_, err = s.SaveVersion(ctx, p.ID, ann.ID, 1, []byte(`{"v":"stale"}`), "")
	var ce *ConflictError
	if !errors.As(err, &ce) || ce.Current != 2 || ce.SavedBy != "ann" || !ce.SavedAt.Equal(c.Now()) {
		t.Fatalf("conflict = %+v (%v)", ce, err)
	}
	// A future version is a conflict too, not a gap.
	if _, err := s.SaveVersion(ctx, p.ID, ann.ID, 9, []byte(`{}`), ""); !errors.As(err, &ce) {
		t.Errorf("err = %v", err)
	}

	// Access rules.
	if _, err := s.SaveVersion(ctx, p.ID, bob.ID, 2, []byte(`{}`), ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("a stranger saving: %v, want ErrNotFound", err)
	}
	s.SetAccess(ctx, p.ID, bob.ID, RoleView)
	if _, err := s.SaveVersion(ctx, p.ID, bob.ID, 2, []byte(`{}`), ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("a viewer saving: %v, want ErrForbidden", err)
	}
	s.SetAccess(ctx, p.ID, bob.ID, RoleEdit)
	if got, err := s.SaveVersion(ctx, p.ID, bob.ID, 2, []byte(`{"v":3}`), "bob's"); err != nil || got.Version != 3 || got.Role != RoleEdit || got.UpdatedBy != "bob" {
		t.Errorf("%+v %v", got, err)
	}

	// History only grows; every version is readable and unchanged.
	vs, err := s.ListVersions(ctx, p.ID, ann.ID)
	if err != nil || len(vs) != 3 || vs[0].Version != 3 || vs[2].Version != 1 || vs[2].Note != "first" || vs[0].CreatedBy != "bob" {
		t.Fatalf("%+v %v", vs, err)
	}
	for v, want := range map[int]string{1: `{"v":1}`, 2: `{"v":2}`, 3: `{"v":3}`} {
		info, blob, err := s.GetVersion(ctx, p.ID, ann.ID, v)
		if err != nil || string(blob) != want || info.SizeBytes != len(want) {
			t.Errorf("version %d: %s %+v %v", v, blob, info, err)
		}
	}
	if _, _, err := s.GetVersion(ctx, p.ID, ann.ID, 4); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	if _, _, err := s.GetVersion(ctx, p.ID, mkUser(t, s, "eve@example.com").ID, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("a stranger reading a version: %v", err)
	}
	if _, blob, err := s.GetPlan(ctx, p.ID, bob.ID); err != nil || string(blob) != `{"v":3}` {
		t.Errorf("current blob %s %v", blob, err)
	}
}

func TestBlobsAreStoredCompressed(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	u := mkUser(t, s, "a@example.com")
	big := []byte(`{"x":"` + strings.Repeat("abcdefgh", 50_000) + `"}`)
	p, err := s.CreatePlan(ctx, u.ID, "Big", big, "")
	if err != nil {
		t.Fatal(err)
	}
	var stored, size int
	if err := s.db.R.QueryRow(`SELECT length(blob), size_bytes FROM plan_versions WHERE plan_id = ?`, p.ID).Scan(&stored, &size); err != nil {
		t.Fatal(err)
	}
	if size != len(big) || stored >= size/10 {
		t.Errorf("stored %d bytes for %d uncompressed", stored, size)
	}
	if _, got, _ := s.GetPlan(ctx, p.ID, u.ID); string(got) != string(big) {
		t.Error("round trip changed the blob")
	}
}

func TestListPlans(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	ann, bob := mkUser(t, s, "ann@example.com"), mkUser(t, s, "bob@example.com")
	a, _ := s.CreatePlan(ctx, ann.ID, "Ann's", []byte(`{}`), "")
	c.Add(time.Hour)
	b, _ := s.CreatePlan(ctx, bob.ID, "Bob's", []byte(`{}`), "")
	c.Add(time.Hour)
	s.CreatePlan(ctx, bob.ID, "Bob's private", []byte(`{}`), "")
	s.SetAccess(ctx, b.ID, ann.ID, RoleView)

	got, err := s.ListPlans(ctx, ann.ID)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[0].ID != b.ID || got[0].Role != RoleView || got[0].OwnerName != "bob" || got[1].ID != a.ID || got[1].Role != RoleOwner {
		t.Errorf("%+v", got)
	}
	if none, err := s.ListPlans(ctx, mkUser(t, s, "eve@example.com").ID); err != nil || none == nil || len(none) != 0 {
		t.Errorf("an empty list must be [] not null: %#v %v", none, err)
	}
}

func TestAuditRecords(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	u := mkUser(t, s, "a@example.com")
	p, _ := s.CreatePlan(ctx, u.ID, "A", []byte(`{}`), "")
	s.SaveVersion(ctx, p.ID, u.ID, 1, []byte(`{}`), "")
	if err := s.Audit(ctx, "", "", "login.failure", map[string]string{"email_hash": "abc"}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.db.R.Query(`SELECT action FROM audit_log ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var a string
		rows.Scan(&a)
		got = append(got, a)
	}
	if strings.Join(got, ",") != "user.create,plan.create,plan.save,login.failure" {
		t.Errorf("audit actions: %v", got)
	}
}

func TestResetToken(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	u := mkUser(t, s, "a@example.com")
	tok, err := s.CreateResetToken(ctx, u.ID)
	if err != nil || len(tok) != 43 {
		t.Fatalf("%q %v", tok, err)
	}
	var n int
	s.db.R.QueryRow(`SELECT count(*) FROM reset_tokens WHERE token_hash = CAST(? AS BLOB)`, tok).Scan(&n)
	if n != 0 {
		t.Error("raw reset token stored")
	}
}

func TestAPITokens(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	u := mkUser(t, s, "a@example.com")
	other := mkUser(t, s, "b@example.com")

	id, tok, err := s.CreateAPIToken(ctx, u.ID, "laptop", 0)
	if err != nil || !strings.HasPrefix(tok, "pp_") || len(tok) != 46 || id == "" {
		t.Fatalf("%q %q %v", id, tok, err)
	}
	var n int
	s.db.R.QueryRow(`SELECT count(*) FROM api_tokens WHERE token_hash = CAST(? AS BLOB)`, tok).Scan(&n)
	if n != 0 {
		t.Error("the raw token is stored")
	}
	got, err := s.LookupAPIToken(ctx, tok)
	if err != nil || got.ID != u.ID {
		t.Fatalf("lookup: %+v %v", got, err)
	}
	for name, bad := range map[string]string{"unknown": "pp_" + strings.Repeat("A", 43), "no prefix": strings.TrimPrefix(tok, "pp_"), "empty": "", "prefix only": "pp_"} {
		if _, err := s.LookupAPIToken(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// A token never works for another user's data: it resolves to its own user only.
	if got, _ := s.LookupAPIToken(ctx, tok); got.ID == other.ID {
		t.Error("token resolved to the wrong user")
	}

	// last_used_at is set, and throttled.
	list, _ := s.ListAPITokens(ctx, u.ID)
	if len(list) != 1 || list[0].Name != "laptop" || list[0].LastUsedAt.IsZero() || list[0].Revoked || !list[0].ExpiresAt.IsZero() {
		t.Errorf("%+v", list)
	}
	first := list[0].LastUsedAt
	c.Add(10 * time.Second)
	s.LookupAPIToken(ctx, tok)
	if l, _ := s.ListAPITokens(ctx, u.ID); !l[0].LastUsedAt.Equal(first) {
		t.Error("last_used_at written again inside the throttle window")
	}

	// Revocation.
	if err := s.RevokeAPIToken(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeAPIToken(ctx, id); err != nil {
		t.Errorf("revoking twice: %v", err)
	}
	if err := s.RevokeAPIToken(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking a missing token: %v", err)
	}
	if _, err := s.LookupAPIToken(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Error("a revoked token still works")
	}
	if l, _ := s.ListAPITokens(ctx, u.ID); !l[0].Revoked {
		t.Error("list does not show it revoked")
	}
}

func TestAPITokenExpiry(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	u := mkUser(t, s, "a@example.com")
	_, tok, _ := s.CreateAPIToken(ctx, u.ID, "short", 48*time.Hour)
	c.Add(47 * time.Hour)
	if _, err := s.LookupAPIToken(ctx, tok); err != nil {
		t.Errorf("before expiry: %v", err)
	}
	c.Add(2 * time.Hour)
	if _, err := s.LookupAPIToken(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Errorf("after expiry: %v", err)
	}
}

func TestDeletingAUserDeletesTheirTokens(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	u := mkUser(t, s, "a@example.com")
	_, tok, _ := s.CreateAPIToken(ctx, u.ID, "x", 0)
	if err := s.DeleteUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LookupAPIToken(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestRenamePlan(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	ann, bob, eve := mkUser(t, s, "ann@example.com"), mkUser(t, s, "bob@example.com"), mkUser(t, s, "eve@example.com")
	p, _ := s.CreatePlan(ctx, ann.ID, "Old", []byte(`{"a":1}`), "")
	viewer := mkUser(t, s, "viewer@example.com")
	s.SetAccess(ctx, p.ID, bob.ID, RoleEdit)
	s.SetAccess(ctx, p.ID, viewer.ID, RoleView)

	c.Add(time.Minute)
	got, err := s.RenamePlan(ctx, p.ID, ann.ID, "Owner's name")
	if err != nil || got.Name != "Owner's name" || got.Version != 1 || !got.UpdatedAt.Equal(p.UpdatedAt) {
		t.Fatalf("owner: %+v %v", got, err)
	}
	if got, err := s.RenamePlan(ctx, p.ID, bob.ID, "Editor's name"); err != nil || got.Name != "Editor's name" || got.Role != RoleEdit {
		t.Errorf("editor: %+v %v", got, err)
	}
	if _, err := s.RenamePlan(ctx, p.ID, viewer.ID, "Viewer's name"); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer: %v", err)
	}
	if _, err := s.RenamePlan(ctx, p.ID, eve.ID, "Stranger's name"); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger: %v", err)
	}
	if _, err := s.RenamePlan(ctx, "missing", ann.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing plan: %v", err)
	}
	// Refused renames change nothing, and a rename makes no version.
	if m, _ := s.PlanMeta(ctx, p.ID, ann.ID); m.Name != "Editor's name" || m.Version != 1 {
		t.Errorf("%+v", m)
	}
	if vs, _ := s.ListVersions(ctx, p.ID, ann.ID); len(vs) != 1 {
		t.Errorf("a rename created a version: %+v", vs)
	}
	// The save after a rename still works with the same If-Match: the name is not part of the version.
	if _, err := s.SaveVersion(ctx, p.ID, ann.ID, 1, []byte(`{"a":2}`), ""); err != nil {
		t.Errorf("save after rename: %v", err)
	}
	dump, _ := s.AuditDump(ctx)
	if strings.Count(dump, "plan.rename") != 2 || !strings.Contains(dump, `"from":"Old","to":"Owner's name"`) {
		t.Errorf("audit:\n%s", dump)
	}
}
