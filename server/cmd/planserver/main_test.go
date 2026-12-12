package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newtovaux/planserver/internal/auth"
)

// capture runs fn and returns what it wrote to stdout and stderr.
func capture(t *testing.T, fn func() error) (string, string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	ro, wo, _ := os.Pipe()
	re, we, _ := os.Pipe()
	os.Stdout, os.Stderr = wo, we
	err := fn()
	wo.Close()
	we.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	o, _ := io.ReadAll(ro)
	e, _ := io.ReadAll(re)
	return string(o), string(e), err
}

func setup(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ORIGIN", "https://plan.example.com")
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "cli.db"))
}

// stdin replaces standard input with s for the rest of the test.
func stdin(t *testing.T, s string) {
	t.Helper()
	r, w, _ := os.Pipe()
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old })
	w.WriteString(s)
	w.Close()
}

func TestUserCreateResetDelete(t *testing.T) {
	setup(t)
	out, _, err := capture(t, func() error { return run([]string{"user", "create", "--email", "Ann@Example.com", "--name", "Ann"}) })
	if err != nil || !strings.Contains(out, "created ann@example.com") || !strings.Contains(out, "https://plan.example.com/reset#token=") {
		t.Fatalf("create: %v\n%s", err, out)
	}
	if _, _, err := capture(t, func() error { return run([]string{"user", "create", "--email", "ann@example.com", "--name", "Again"}) }); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("duplicate: %v", err)
	}
	out, _, err = capture(t, func() error { return run([]string{"user", "reset", "--email", "ann@example.com"}) })
	if err != nil || !strings.Contains(out, "/reset#token=") {
		t.Errorf("reset: %v\n%s", err, out)
	}
	if _, _, err := capture(t, func() error { return run([]string{"user", "reset", "--email", "ghost@example.com"}) }); err == nil {
		t.Error("reset for an unknown user succeeded")
	}

	// A user who owns a plan cannot be deleted; the plan is listed.
	ctx := context.Background()
	_, d, st, err := openStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := st.UserByEmail(ctx, "ann@example.com")
	p, err := st.CreatePlan(ctx, u.ID, "Alpha plan", []byte(`{}`), "")
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	_, stderr, err := capture(t, func() error { return run([]string{"user", "delete", "--email", "ann@example.com"}) })
	if err == nil || !strings.Contains(stderr, p.ID) || !strings.Contains(stderr, "Alpha plan") {
		t.Errorf("delete of an owner: %v\n%s", err, stderr)
	}
	_, d, st, _ = openStore(ctx)
	if _, err := st.UserByEmail(ctx, "ann@example.com"); err != nil {
		t.Error("the owner was deleted anyway")
	}
	d.Close()

	capture(t, func() error { return run([]string{"user", "create", "--email", "bob@example.com", "--name", "Bob"}) })
	if out, _, err := capture(t, func() error { return run([]string{"user", "delete", "--email", "bob@example.com"}) }); err != nil || !strings.Contains(out, "deleted bob@example.com") {
		t.Errorf("delete: %v %s", err, out)
	}
}

func TestUserCreateWithPasswordFromStdin(t *testing.T) {
	setup(t)
	stdin(t, "a perfectly fine passphrase\n")
	out, _, err := capture(t, func() error {
		return run([]string{"user", "create", "--email", "ann@example.com", "--name", "Ann", "--password-stdin"})
	})
	if err != nil || strings.Contains(out, "reset") {
		t.Fatalf("%v\n%s", err, out)
	}
	_, d, st, _ := openStore(context.Background())
	defer d.Close()
	u, err := st.UserByEmail(context.Background(), "ann@example.com")
	if err != nil || !u.HasPassword() {
		t.Fatalf("%+v %v", u, err)
	}
	if ok, _ := auth.Verify("a perfectly fine passphrase", u.PasswordHash); !ok {
		t.Error("stored hash does not verify")
	}
}

func TestUserCreateRefusesWeakPassword(t *testing.T) {
	setup(t)
	stdin(t, "short\n")
	if _, _, err := capture(t, func() error {
		return run([]string{"user", "create", "--email", "ann@example.com", "--name", "Ann", "--password-stdin"})
	}); err == nil {
		t.Error("a short password was accepted")
	}
}

func TestBadConfigFailsFast(t *testing.T) {
	t.Setenv("APP_ORIGIN", "")
	if _, _, err := capture(t, func() error { return run([]string{"migrate"}) }); err == nil || !strings.Contains(err.Error(), "APP_ORIGIN") {
		t.Errorf("%v", err)
	}
	if _, _, err := capture(t, func() error { return run([]string{"bogus"}) }); err == nil {
		t.Error("unknown command accepted")
	}
}

func TestTokenCommands(t *testing.T) {
	setup(t)
	capture(t, func() error { return run([]string{"user", "create", "--email", "ann@example.com", "--name", "Ann"}) })

	out, _, err := capture(t, func() error {
		return run([]string{"token", "create", "--email", "ann@example.com", "--name", "laptop", "--days", "30"})
	})
	if err != nil || !strings.Contains(out, "pp_") {
		t.Fatalf("create: %v\n%s", err, out)
	}
	var tok, id string
	for _, f := range strings.Fields(out) {
		if strings.HasPrefix(f, "pp_") {
			tok = f
		}
	}
	id = strings.Fields(out)[1]
	ctx := context.Background()
	_, d, st, _ := openStore(ctx)
	if u, err := st.LookupAPIToken(ctx, tok); err != nil || u.Email != "ann@example.com" {
		t.Errorf("the printed token does not work: %v", err)
	}
	d.Close()

	out, _, err = capture(t, func() error { return run([]string{"token", "list", "--email", "ann@example.com"}) })
	if err != nil || !strings.Contains(out, id) || !strings.Contains(out, "laptop") || !strings.Contains(out, "active") || strings.Contains(out, tok) {
		t.Errorf("list: %v\n%s", err, out)
	}
	if _, _, err := capture(t, func() error { return run([]string{"token", "revoke", "--id", id}) }); err != nil {
		t.Fatal(err)
	}
	out, _, _ = capture(t, func() error { return run([]string{"token", "list", "--email", "ann@example.com"}) })
	if !strings.Contains(out, "revoked") {
		t.Errorf("list after revoke:\n%s", out)
	}
	_, d, st, _ = openStore(ctx)
	if _, err := st.LookupAPIToken(ctx, tok); err == nil {
		t.Error("a revoked token still works")
	}
	d.Close()

	for name, args := range map[string][]string{
		"no name":      {"token", "create", "--email", "ann@example.com"},
		"unknown user": {"token", "create", "--email", "ghost@example.com", "--name", "x"},
		"bad days":     {"token", "create", "--email", "ann@example.com", "--name", "x", "--days", "-1"},
		"revoke none":  {"token", "revoke", "--id", "nope"},
		"no sub":       {"token"},
	} {
		if _, _, err := capture(t, func() error { return run(args) }); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
