// Command planserver is the Programme Plan API server and its admin CLI.
package main

import (
	"fmt"
	"os"
)

const usage = `usage: planserver <command>

commands:
  serve                                 run the API server
  migrate                               apply database migrations and exit
  healthcheck                           exit 0 if the local server answers /healthz (for Docker)
  user create --email E --name N [--password-stdin | --prompt-password]
                                        create a user; without a password flag, print a one-time reset link
  user reset  --email E                 print a one-time password reset link (account recovery)
  user delete --email E                 delete a user (refused while they own plans)
  token create --email E --name N [--days D]
                                        issue an API token (for the webapp when it is not on the API's origin)
  token list   --email E                list a user's tokens
  token revoke --id ID                  revoke a token

configuration is read from the environment: APP_ORIGIN (required), CORS_ORIGINS, DB_PATH, LISTEN_ADDR, and others.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "planserver:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("no command given")
	}
	switch args[0] {
	case "serve":
		return serve()
	case "migrate":
		return migrate()
	case "healthcheck":
		return healthcheck()
	case "user":
		return userCmd(args[1:])
	case "token":
		return tokenCmd(args[1:])
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	fmt.Fprint(os.Stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}
