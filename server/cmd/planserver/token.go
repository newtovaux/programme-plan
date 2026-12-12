package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/newtovaux/planserver/internal/store"
)

func tokenCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("token needs a subcommand: create, list or revoke")
	}
	fs := flag.NewFlagSet("token "+args[0], flag.ContinueOnError)
	email := fs.String("email", "", "the user the token belongs to (create, list)")
	name := fs.String("name", "", "a label so you can tell tokens apart, such as \"laptop\" (create)")
	days := fs.Int("days", 0, "expire after this many days; 0 means never (create)")
	id := fs.String("id", "", "the token id shown by 'token list' (revoke)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	ctx := context.Background()
	_, d, st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer d.Close()

	user := func() (store.User, error) {
		if strings.TrimSpace(*email) == "" {
			return store.User{}, errors.New("--email is required")
		}
		u, err := st.UserByEmail(ctx, *email)
		if err != nil {
			return store.User{}, fmt.Errorf("no user with email %s", store.NormalizeEmail(*email))
		}
		return u, nil
	}

	switch args[0] {
	case "create":
		u, err := user()
		if err != nil {
			return err
		}
		label := strings.TrimSpace(*name)
		if label == "" || len(label) > 100 {
			return errors.New("--name is required (up to 100 characters), for example --name laptop")
		}
		if *days < 0 || *days > 3650 {
			return errors.New("--days must be from 0 to 3650")
		}
		tid, tok, err := st.CreateAPIToken(ctx, u.ID, label, time.Duration(*days)*24*time.Hour)
		if err != nil {
			return err
		}
		fmt.Printf("Token %s (%s) for %s. Copy it now: it is not stored and cannot be shown again.\n\n%s\n", tid, label, u.Email, tok)
		return nil
	case "list":
		u, err := user()
		if err != nil {
			return err
		}
		toks, err := st.ListAPITokens(ctx, u.ID)
		if err != nil {
			return err
		}
		if len(toks) == 0 {
			fmt.Println("no tokens")
		}
		for _, t := range toks {
			state := "active"
			switch {
			case t.Revoked:
				state = "revoked"
			case !t.ExpiresAt.IsZero() && !time.Now().Before(t.ExpiresAt):
				state = "expired"
			}
			last := "never used"
			if !t.LastUsedAt.IsZero() {
				last = "last used " + t.LastUsedAt.Format(time.RFC3339)
			}
			exp := "no expiry"
			if !t.ExpiresAt.IsZero() {
				exp = "expires " + t.ExpiresAt.Format(time.RFC3339)
			}
			fmt.Printf("%s  %-8s  %s  (%s, %s)\n", t.ID, state, t.Name, exp, last)
		}
		return nil
	case "revoke":
		if strings.TrimSpace(*id) == "" {
			return errors.New("--id is required (see 'token list')")
		}
		if err := st.RevokeAPIToken(ctx, strings.TrimSpace(*id)); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return errors.New("no token with that id")
			}
			return err
		}
		fmt.Println("revoked", *id)
		return nil
	}
	return fmt.Errorf("unknown token subcommand %q", args[0])
}
