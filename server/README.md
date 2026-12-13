# planserver

A small Go API that stores and versions programme plans for the Programme Plan app. It also serves the Programme Plan app itself at `/`, so the app and the API can share one address. See the project brief for the full design; this file is expanded in the final phase.

## Run it in Docker

You need Docker with Compose. From this directory, create your settings file and start it:

```sh
cp .env.example .env
$EDITOR .env          # set APP_ORIGIN, at least
docker compose up -d --build
```

`APP_ORIGIN` is the address people use in the browser (your reverse proxy's address), not the container's. It is required, and `http` is accepted only for `localhost`. It lives in `.env` because Compose needs it for every command, including `docker compose exec`; without it you get "required variable APP_ORIGIN is missing a value". You can also set it for one command: `APP_ORIGIN=https://plan.example.com docker compose exec ...`.

The API is published on `127.0.0.1:8090` (change it with `HOST_PORT`). Point the reverse proxy at it (everything, since it serves the app at `/` as well as `/api/*` and `/healthz`). Check it is up:

```sh
curl http://127.0.0.1:8090/healthz     # {"status":"ok"}
```

### Create the first user

There is no sign-up without an invite, so create the first user with the CLI inside the container:

```sh
docker compose exec planserver /planserver user create --email you@example.com --name "Your Name" --prompt-password
```

or, without a terminal, `echo 'a long passphrase' | docker compose exec -T planserver /planserver user create --email you@example.com --name "You" --password-stdin`.

Other commands: `user reset --email E` prints a one-time reset link, `user delete --email E` deletes a user who owns no plans.

### Data

The database lives in the `planserver-data` volume, mounted at `/data`. The container runs as a non-root user with a read-only filesystem and no capabilities. Back the volume up before upgrading.

### Logs

From this directory:

```sh
docker compose logs planserver              # everything so far
docker compose logs -f planserver           # follow live (Ctrl+C to stop)
docker compose logs --tail 50 planserver    # the last 50 lines
docker compose logs --since 10m planserver  # the last 10 minutes
```

Without Compose, use `docker logs -f <container>` (find the name with `docker ps`).

There is one JSON line per request, plus startup and shutdown lines:

```json
{"time":"…","level":"INFO","msg":"request","method":"PUT","path":"/api/plans/abc…","status":409,"bytes":174,"ms":0,"ip":"172.18.0.1","user":"…"}
```

- `status` is the HTTP status, `path` the endpoint, `user` the signed-in user's id (empty if not signed in) and `ip` the caller's address.
- A preflight `OPTIONS` with status 405 usually means the page's origin is not in `CORS_ORIGINS`. A 401 on `/api/me` means a bad, revoked or expired token.
- `"level":"ERROR"` lines are server-side problems. Their details are logged here and never sent to the client.
- Passwords, tokens, cookies, plan contents and query strings are never logged.
- To see only failing requests: `docker compose logs --no-log-prefix planserver | jq -c 'select(.status >= 400)'`.

Docker keeps the logs until the container is removed (`docker compose down`). They are not in the database volume.

### Configuration

Set these in `.env` (defaults in brackets): `APP_ORIGIN` (required), `RP_ID`, `RP_NAME` [Programme Plan], `MAX_BLOB_BYTES` [5242880], `TRUST_PROXY` [false: set true behind Caddy], `CORS_ORIGINS` [empty], `SESSION_IDLE` [168h], `SESSION_MAX` [720h]. `HOST_PORT` [8090] picks the published port. `LISTEN_ADDR` and `DB_PATH` are fixed by the image.

The session cookie is named `__Host-session` and is `Secure`, so browsers only send it over HTTPS (or from `localhost`).

## The app at `/`

Open the server's address (for example `http://localhost:8090/`, or your `APP_ORIGIN`) and you get the Programme Plan app. Then **File → Server…** takes that same address and a token, and no `CORS_ORIGINS` setting is needed because the app and the API share an origin. Nothing else is served: other paths return the JSON 404.

- The page is sent with a strict Content-Security-Policy: scripts are allowed only by hash (the file's own script), and the page may only call its own origin. To save to a different server, use the app from a file or another host instead.
- The server embeds a copy of `programme-plan.html` (`server/internal/web/programme-plan.html`). After changing the app, run `make sync-web` in `server/`; `go test` fails if the copy is stale.
- Plans are saved in the browser's `localStorage` per address, so the copy at `http://localhost:8090/` and a copy opened from a file are separate (export and import to move a plan between them).

## Let the webapp use it (API tokens and CORS)

The webapp's **File → Server…** takes the server's address and an API token. A token lets a page that is not on the server's own origin (such as `programme-plan.html` opened from disk) call the API without a cookie. Cookie sessions are unchanged.

1. Create a token for a user. It is shown once, stored only as a hash, and can expire:

   ```sh
   docker compose exec planserver /planserver token create --email you@example.com --name laptop --days 90
   docker compose exec planserver /planserver token list --email you@example.com
   docker compose exec planserver /planserver token revoke --id <id>
   ```

2. Tell the server which pages may call it from a browser, in `.env`'s `CORS_ORIGINS` (comma separated, no wildcards):

   ```sh
   # in .env:  CORS_ORIGINS=null,file://
   docker compose up -d
   ```

   `null` allows a webapp opened from a file (some browsers send `file://` instead: list both, `null,file://`). Add `https://other.example.com` for a hosted copy. Leave it empty to allow only the same origin. CORS never allows cookies cross-origin, so those calls need a token.

Using the hosted app at `https://newtovaux.github.io` with a server on the same computer: set `CORS_ORIGINS=https://newtovaux.github.io` in `.env`, restart with `docker compose up -d --build`, and enter `http://localhost:8090` (include the port) in File → Server…. Chrome and Firefox let an https page call `localhost` over plain http, and Chrome may ask to allow access to devices on your local network: allow it. Safari does not allow it. For any other machine, use an https address.

A token acts as its user: it can read and save that user's plans, and nothing else. Treat it like a password. A page served over https can't call a plain http server, so put the API behind https.

### Brute-force protection

Failed logins and invalid API tokens are rate limited with an escalating lockout (for example, 5 wrong passwords from one address for one account locks that address out for 30 seconds, then 60, and so on up to 15 minutes). Limits are per address, per account and per address and account, and are the same for unknown emails, so they reveal nothing. Details are in [API.md](API.md#rate-limiting).

Counters live in memory and reset when the server restarts. If the server runs behind a reverse proxy, set `TRUST_PROXY=true` so the real client address is used; without it every client looks like the proxy and they all share one limit.

## API reference

Every endpoint, with curl examples and real responses, is in [API.md](API.md).

## Develop

```sh
make test    # go test -race ./...
make lint    # go vet, staticcheck, govulncheck
make build   # static binary in bin/
make run     # APP_ORIGIN=http://localhost:8000 go run ./cmd/planserver serve
```
