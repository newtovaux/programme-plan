# planserver

A small Go API that stores and versions programme plans for the Programme Plan app. API only: it does not serve or change the frontend. See the project brief for the full design; this file is expanded in the final phase.

## Run it in Docker

You need Docker with Compose. From this directory:

```sh
APP_ORIGIN=https://plan.example.com docker compose up -d --build
```

`APP_ORIGIN` is the address people use in the browser (your reverse proxy's address), not the container's. It is required. `http` is accepted only for `localhost`.

The API is published on `127.0.0.1:8090` (change it with `HOST_PORT`). Point the reverse proxy's `/api/*` and `/healthz` at it. Check it is up:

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

### Configuration

Set these in the compose file's `environment:` (defaults in brackets): `APP_ORIGIN` (required), `RP_ID`, `RP_NAME` [Programme Plan], `MAX_BLOB_BYTES` [5242880], `TRUST_PROXY` [false: set true behind Caddy], `SESSION_IDLE` [168h], `SESSION_MAX` [720h]. `LISTEN_ADDR` and `DB_PATH` are fixed by the image.

The session cookie is named `__Host-session` and is `Secure`, so browsers only send it over HTTPS (or from `localhost`).

## Develop

```sh
make test    # go test -race ./...
make lint    # go vet, staticcheck, govulncheck
make build   # static binary in bin/
make run     # APP_ORIGIN=http://localhost:8000 go run ./cmd/planserver serve
```
