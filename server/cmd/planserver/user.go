package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/newtovaux/planserver/internal/auth"
	"github.com/newtovaux/planserver/internal/config"
	"github.com/newtovaux/planserver/internal/store"
)

func userCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("user needs a subcommand: create, reset or delete")
	}
	fs := flag.NewFlagSet("user "+args[0], flag.ContinueOnError)
	email := fs.String("email", "", "the user's email address")
	name := fs.String("name", "", "display name (create only)")
	stdin := fs.Bool("password-stdin", false, "read the password from standard input (create only)")
	prompt := fs.Bool("prompt-password", false, "ask for the password on the terminal (create only)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if strings.TrimSpace(*email) == "" {
		return errors.New("--email is required")
	}
	ctx := context.Background()
	cfg, d, st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer d.Close()

	switch args[0] {
	case "create":
		return userCreate(ctx, cfg, st, *email, *name, *stdin, *prompt)
	case "reset":
		u, err := st.UserByEmail(ctx, *email)
		if err != nil {
			return fmt.Errorf("no user with email %s", store.NormalizeEmail(*email))
		}
		return printResetLink(ctx, cfg, st, u)
	case "delete":
		u, err := st.UserByEmail(ctx, *email)
		if err != nil {
			return fmt.Errorf("no user with email %s", store.NormalizeEmail(*email))
		}
		err = st.DeleteUser(ctx, u.ID)
		var owns *store.OwnsPlansError
		if errors.As(err, &owns) {
			fmt.Fprintf(os.Stderr, "%s owns %d plan(s). Transfer ownership or delete them first:\n", u.Email, len(owns.Plans))
			for _, p := range owns.Plans {
				fmt.Fprintf(os.Stderr, "  %s  %s\n", p.ID, p.Name)
			}
			return errors.New("user not deleted")
		}
		if err != nil {
			return err
		}
		fmt.Println("deleted", u.Email)
		return nil
	}
	return fmt.Errorf("unknown user subcommand %q", args[0])
}

func userCreate(ctx context.Context, cfg config.Config, st *store.Store, email, name string, stdin, prompt bool) error {
	email = store.NormalizeEmail(email)
	name = strings.TrimSpace(name)
	if !strings.Contains(email, "@") || len(email) > 254 {
		return errors.New("--email is not a valid address")
	}
	if name == "" {
		return errors.New("--name is required")
	}
	hash := ""
	if stdin || prompt {
		pw, err := readPassword(prompt)
		if err != nil {
			return err
		}
		if err := auth.CheckPassword(pw); err != nil {
			return err
		}
		if hash, err = auth.Hash(pw, auth.DefaultParams); err != nil {
			return err
		}
	}
	u, err := st.CreateUser(ctx, email, name, hash)
	if errors.Is(err, store.ErrExists) {
		return fmt.Errorf("a user with email %s already exists", email)
	}
	if err != nil {
		return err
	}
	fmt.Println("created", u.Email)
	if hash == "" {
		return printResetLink(ctx, cfg, st, u)
	}
	return nil
}

// printResetLink issues a one-time token and prints the link to give to the user. The token sits in the
// URL fragment, so it is never sent to a server or written to an access log by simply opening the link.
func printResetLink(ctx context.Context, cfg config.Config, st *store.Store, u store.User) error {
	tok, err := st.CreateResetToken(ctx, u.ID)
	if err != nil {
		return err
	}
	fmt.Printf("One-time reset link for %s (valid for %s, works once):\n%s/reset#token=%s\n", u.Email, store.ResetTTL, cfg.AppOrigin, tok)
	return nil
}

// readPassword reads one line. On a terminal it turns echo off with stty (the standard library cannot) and asks twice.
func readPassword(interactive bool) (string, error) {
	r := bufio.NewReader(os.Stdin)
	if !interactive {
		line, err := r.ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password on standard input")
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	off := exec.Command("stty", "-echo")
	off.Stdin = os.Stdin
	if err := off.Run(); err != nil {
		return "", errors.New("cannot turn off terminal echo (is this a terminal?); use --password-stdin instead")
	}
	defer func() {
		on := exec.Command("stty", "echo")
		on.Stdin = os.Stdin
		on.Run()
		fmt.Fprintln(os.Stderr)
	}()
	ask := func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		line, err := r.ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password entered")
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	a, err := ask("Password: ")
	if err != nil {
		return "", err
	}
	b, err := ask("\nAgain: ")
	if err != nil {
		return "", err
	}
	if a != b {
		return "", errors.New("the passwords do not match")
	}
	return a, nil
}
