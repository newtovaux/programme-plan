# planserver API

HTTP/JSON API for storing Programme Plan documents. All examples below are real
responses from a running server (ids and timestamps will differ).

```sh
BASE=http://localhost:8090      # where the server is listening
TOKEN=pp_...                    # a personal API token (see "Getting a token")
```

## Contents

- [Conventions](#conventions)
- [Getting a token](#getting-a-token)
- [Authentication](#authentication)
- [Errors](#errors)
- [Endpoints](#endpoints)
  - [GET /](#get-)
  - [GET /healthz](#get-healthz)
  - [POST /api/auth/login](#post-apiauthlogin)
  - [POST /api/auth/logout](#post-apiauthlogout)
  - [GET /api/me](#get-apime)
  - [GET /api/plans](#get-apiplans)
  - [POST /api/plans](#post-apiplans)
  - [GET /api/plans/{id}](#get-apiplansid)
  - [PUT /api/plans/{id}](#put-apiplansid)
  - [PATCH /api/plans/{id}](#patch-apiplansid)
  - [GET /api/plans/{id}/versions](#get-apiplansidversions)
  - [GET /api/plans/{id}/versions/{v}](#get-apiplansidversionsv)
- [Concurrency: ETag and If-Match](#concurrency-etag-and-if-match)
- [CORS](#cors)
- [Rate limiting](#rate-limiting)
- [Limits](#limits)
- [Not implemented yet](#not-implemented-yet)

## Conventions

- Request and response bodies are JSON (`Content-Type: application/json`).
  Request bodies reject unknown fields.
- Timestamps are RFC 3339, UTC, to the second.
- Ids are opaque URL-safe strings.
- A **plan** is any JSON object (the Programme Plan app's own format). The server
  stores it as-is and does not interpret it.
- Plans have a `version` that only ever grows. Every save adds a new version;
  nothing is overwritten.
- `role` is your role on the plan: `owner`, `editor` or `viewer`.
- A plan you cannot see is reported as `404`, never `403`. A `viewer` who tries to
  write gets `403`.

## Getting a token

Create a token with the CLI on the server. With Docker:

```sh
docker compose exec planserver /planserver token create \
  --email you@example.com --name laptop --days 90
```

The last line printed is the token (shown once; only a hash is stored). Also:

```sh
docker compose exec planserver /planserver token list   --email you@example.com
docker compose exec planserver /planserver token revoke --id <token-id>
```

Omit `--days` for a token that never expires. Tokens start with `pp_`.

## Authentication

Two ways to authenticate; use whichever fits.

| Method | How | Use for |
| --- | --- | --- |
| **API token** | `Authorization: Bearer $TOKEN` | scripts, and the Programme Plan app from any origin |
| **Session cookie** | `POST /api/auth/login`, then send the `__Host-session` cookie | a browser app served from the server's own origin |

Rules:

- A request with an `Authorization` header is judged by the token alone. An invalid,
  revoked or expired token is `401 invalid_token`; it never falls back to a cookie.
- **CSRF protection** applies to every non-`GET` request: the `Content-Type` must be
  JSON, and for cookie auth the `Origin` header must equal the server's `APP_ORIGIN`.
  Bearer requests skip the `Origin` check (a cross-site page can't forge a header
  it doesn't know), except on `/api/auth/*`, which always checks it.
- The session cookie is `__Host-session`: `HttpOnly; Secure; SameSite=Strict`, with
  idle and absolute timeouts.

## Errors

Every error has the same shape:

```json
{"error":{"code":"not_found","message":"no such plan"}}
```

`code` is stable and meant for programs; `message` is for people. Some errors add
fields (see `version_conflict`).

| Status | `code` | Meaning |
| --- | --- | --- |
| 400 | `bad_json` | Body isn't valid JSON for this endpoint (includes unknown fields) |
| 400 | `invalid_plan` | `blob` isn't a JSON object |
| 401 | `unauthenticated` | No credentials supplied |
| 401 | `invalid_token` | Token is wrong, revoked or expired |
| 401 | `invalid_credentials` | Wrong email or password at login |
| 403 | `bad_origin` | `Origin` doesn't match `APP_ORIGIN` |
| 403 | `forbidden` | Your role doesn't allow this (e.g. a `viewer` writing) |
| 404 | `not_found` | No such plan, version or endpoint (also: a plan you can't see) |
| 405 | `method_not_allowed` | Wrong HTTP method for the path |
| 409 | `version_conflict` | `If-Match` is stale (see [Concurrency](#concurrency-etag-and-if-match)) |
| 413 | `too_large` | Plan exceeds `MAX_BLOB_BYTES` |
| 415 | `unsupported_media_type` | Missing `Content-Type: application/json` |
| 428 | `precondition_required` | `PUT` without `If-Match` |
| 429 | `rate_limited` | Too many failed logins or bad tokens (see [Rate limiting](#rate-limiting)) |

## Endpoints

The examples assume:

```sh
BASE=http://localhost:8090
TOKEN=pp_...
```

### GET /

Also `GET /programme-plan.html`. Returns the Programme Plan app (HTML), so the server
can host the app and API on one origin. No authentication. It supports `HEAD` and
`ETag` / `If-None-Match` (answers `304`). The page carries its own
`Content-Security-Policy` (script by hash, `connect-src 'self'`); API responses keep
the locked-down `default-src 'none'`.

```sh
curl -si $BASE/ | head -8
```

```
HTTP/1.1 200 OK
Cache-Control: no-cache
Content-Type: text/html; charset=utf-8
Content-Security-Policy: default-src 'none'; script-src 'sha256-...'; style-src 'unsafe-inline'; img-src data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'
Etag: "5ts-mRrC6LMXqV0b"
```

### GET /healthz

Liveness check. No authentication.

```sh
curl -s $BASE/healthz
```

```json
{"status":"ok"}
```

### POST /api/auth/login

Sign in with a password and receive a session cookie. Cookie auth is meant for a
browser app on the server's own origin; scripts should use a token. The `Origin`
header must equal `APP_ORIGIN`, and `Secure` cookies are only stored over HTTPS
(or `localhost` in most browsers).

| Body field | Type | |
| --- | --- | --- |
| `email` | string | required |
| `password` | string | required |

```sh
curl -si -c cookies.txt \
  -H 'Origin: http://localhost:8000' \
  -H 'Content-Type: application/json' \
  -X POST $BASE/api/auth/login \
  -d '{"email":"you@example.com","password":"a perfectly fine passphrase"}'
```

```
HTTP/1.1 200 OK
Set-Cookie: __Host-session=8wnbfi89...; Path=/; Max-Age=2591999; HttpOnly; Secure; SameSite=Strict

{"id":"-RuQM8E4ofQPQQrsdySgdw","email":"you@example.com","display_name":"Dan S","has_password":true,"created_at":"2026-12-12T21:36:54Z"}
```

Response: the [user object](#get-apime). Errors: `401 invalid_credentials`,
`403 bad_origin`, `429 rate_limited`.

### POST /api/auth/logout

Ends the current **session** (cookie auth). Returns `204 No Content`. A bearer
token has no session to end, so it is not logged out this way: revoke it with
`planserver token revoke`. Without a session it returns `401`.

```sh
curl -si -b cookies.txt \
  -H 'Origin: http://localhost:8000' \
  -H 'Content-Type: application/json' \
  -X POST $BASE/api/auth/logout
```

```
HTTP/1.1 204 No Content
```

### GET /api/me

Who am I? Also the quickest way to test a token.

```sh
curl -s -H "Authorization: Bearer $TOKEN" $BASE/api/me
```

```json
{"id":"-RuQM8E4ofQPQQrsdySgdw","email":"you@example.com","display_name":"Dan S","has_password":true,"created_at":"2026-12-12T21:36:54Z"}
```

Without credentials:

```sh
curl -s $BASE/api/me
```

```json
{"error":{"code":"unauthenticated","message":"sign in first"}}
```

### GET /api/plans

List the plans you can access (without their contents).

```sh
curl -s -H "Authorization: Bearer $TOKEN" $BASE/api/plans
```

```json
{"plans":[{"id":"viKJcAhWEzQkRbwAr1i6RA","name":"Alpha","role":"owner","owner_name":"Dan S","version":1,"updated_at":"2026-12-12T21:36:55Z","updated_by":"Dan S","created_at":"2026-12-12T21:36:55Z","size_bytes":33}]}
```

Plan summary fields:

| Field | |
| --- | --- |
| `id` | plan id |
| `name` | display name (kept separately from the plan contents) |
| `role` | your role: `owner`, `editor`, `viewer` |
| `owner_name` | display name of the owner |
| `version` | latest version number |
| `updated_at`, `updated_by` | when and by whom the latest version was saved |
| `created_at` | when the plan was created |
| `size_bytes` | size of the latest version's JSON |

### POST /api/plans

Create a plan, saved as version 1. You become its owner.

| Body field | Type | |
| --- | --- | --- |
| `name` | string | required, shown in lists |
| `blob` | object | required, the plan JSON |
| `note` | string | optional, a label for this version |

```sh
curl -si -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -X POST $BASE/api/plans \
  -d '{"name":"Alpha","blob":{"name":"Alpha","workstreams":[]},"note":"first"}'
```

```
HTTP/1.1 201 Created
Etag: "1"
Location: /api/plans/viKJcAhWEzQkRbwAr1i6RA

{"id":"viKJcAhWEzQkRbwAr1i6RA","name":"Alpha","role":"owner","owner_name":"Dan S","version":1,"updated_at":"2026-12-12T21:36:55Z","updated_by":"Dan S","created_at":"2026-12-12T21:36:55Z","size_bytes":33}
```

Errors: `400 invalid_plan` when `blob` isn't an object, `413 too_large`.

```sh
curl -s -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -X POST $BASE/api/plans -d '{"name":"x","blob":[1]}'
```

```json
{"error":{"code":"invalid_plan","message":"the plan must be a JSON object"}}
```

### GET /api/plans/{id}

Fetch a plan and its latest contents. The `ETag` header is the version.

```sh
ID=viKJcAhWEzQkRbwAr1i6RA
curl -si -H "Authorization: Bearer $TOKEN" $BASE/api/plans/$ID
```

```
HTTP/1.1 200 OK
Etag: "1"

{"id":"viKJcAhWEzQkRbwAr1i6RA","name":"Alpha","role":"owner","owner_name":"Dan S","version":1,"updated_at":"2026-12-12T21:36:55Z","updated_by":"Dan S","created_at":"2026-12-12T21:36:55Z","size_bytes":33,"blob":{"name":"Alpha","workstreams":[]}}
```

Same fields as the summary, plus `blob` (the plan). Unknown or inaccessible id:

```json
{"error":{"code":"not_found","message":"no such plan"}}
```

### PUT /api/plans/{id}

Save a new version. Requires `owner` or `editor`. **`If-Match` is mandatory**: send
the version you loaded, quoted.

| Body field | Type | |
| --- | --- | --- |
| `blob` | object | required, the whole plan (not a patch) |
| `note` | string | optional, a label for this version |

```sh
curl -si -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'If-Match: "1"' \
  -X PUT $BASE/api/plans/$ID \
  -d '{"blob":{"name":"Alpha v2","workstreams":[]},"note":"second"}'
```

```
HTTP/1.1 200 OK
Etag: "2"

{"id":"viKJcAhWEzQkRbwAr1i6RA","name":"Alpha","role":"owner","owner_name":"Dan S","version":2,"updated_at":"2026-12-12T21:36:55Z","updated_by":"Dan S","created_at":"2026-12-12T21:36:55Z","size_bytes":36}
```

The response is the new summary. The `name` is not changed by `PUT`; use
[PATCH](#patch-apiplansid).

Without `If-Match`:

```json
{"error":{"code":"precondition_required","message":"send If-Match: \"<version>\" with the version you loaded"}}
```

With a stale `If-Match` (409). The extra fields say who saved the newer version:

```json
{"error":{"code":"version_conflict","current_version":2,"message":"the plan is now at version 2; reload it and try again","saved_at":"2026-12-12T21:36:55Z","saved_by":"Dan S"}}
```

### PATCH /api/plans/{id}

Rename a plan. Requires `owner` or `editor`. Creates no new version and needs no
`If-Match`.

| Body field | Type | |
| --- | --- | --- |
| `name` | string | required |

```sh
curl -s -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -X PATCH $BASE/api/plans/$ID \
  -d '{"name":"Alpha (renamed)"}'
```

```json
{"id":"viKJcAhWEzQkRbwAr1i6RA","name":"Alpha (renamed)","role":"owner","owner_name":"Dan S","version":2,"updated_at":"2026-12-12T21:36:55Z","updated_by":"Dan S","created_at":"2026-12-12T21:36:55Z","size_bytes":36}
```

### GET /api/plans/{id}/versions

The version history, newest first (without contents).

```sh
curl -s -H "Authorization: Bearer $TOKEN" $BASE/api/plans/$ID/versions
```

```json
{"versions":[{"version":2,"size_bytes":36,"note":"second","created_at":"2026-12-12T21:36:55Z","created_by":"Dan S"},{"version":1,"size_bytes":33,"note":"first","created_at":"2026-12-12T21:36:55Z","created_by":"Dan S"}]}
```

### GET /api/plans/{id}/versions/{v}

A single historical version, including its contents.

```sh
curl -s -H "Authorization: Bearer $TOKEN" $BASE/api/plans/$ID/versions/1
```

```json
{"version":1,"size_bytes":33,"note":"first","created_at":"2026-12-12T21:36:55Z","created_by":"Dan S","blob":{"name":"Alpha","workstreams":[]}}
```

Reading an old version does not change the current one. (There is no restore
endpoint yet; to roll back, `PUT` the old `blob` as a new version.)

## Concurrency: ETag and If-Match

Saving uses optimistic locking so two people (or two browser tabs) can't silently
overwrite each other.

1. `GET` the plan. Remember its `version` (also the `ETag`).
2. `PUT` with `If-Match: "<version>"`.
3. If someone saved in between you get `409 version_conflict` with `current_version`.
   Fetch the latest, merge, and retry with the new version.

A quick script for step 1–2:

```sh
V=$(curl -s -H "Authorization: Bearer $TOKEN" $BASE/api/plans/$ID | jq .version)
curl -s -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -H "If-Match: \"$V\"" -X PUT $BASE/api/plans/$ID -d @plan.json
```

where `plan.json` is `{"blob": { ... }}`.

## CORS

Browsers on other origins (including the Programme Plan app opened from `file://`
or a hosted page) can only call the API if their origin is listed in the server's
`CORS_ORIGINS`. This is opt-in and exact; wildcards are rejected. Use `null` and
`file://` for an app opened from disk, and e.g. `https://newtovaux.github.io` for a
hosted one.

For a listed origin the server answers preflights (and Chrome's local-network
preflight, with `Access-Control-Allow-Private-Network`) and adds CORS headers.
Credentials (cookies) are never allowed cross-origin: use a token.

```sh
curl -si -X OPTIONS $BASE/api/plans/$ID \
  -H 'Origin: null' \
  -H 'Access-Control-Request-Method: PUT' \
  -H 'Access-Control-Request-Headers: authorization,content-type,if-match'
```

```
HTTP/1.1 204 No Content
Access-Control-Allow-Headers: Authorization, Content-Type, If-Match
Access-Control-Allow-Methods: GET, POST, PUT, PATCH, DELETE
Access-Control-Allow-Origin: null
Access-Control-Expose-Headers: ETag, Location, Retry-After
Access-Control-Max-Age: 600
```

An origin that isn't listed gets no `Access-Control-*` headers, so the browser
blocks the call.

## Rate limiting

Repeated failures are slowed down with an escalating lockout. A blocked request is
answered before any password or token is checked, so even the right credentials are
refused until the wait is over:

```
HTTP/1.1 429 Too Many Requests
Retry-After: 30

{"error":{"code":"rate_limited","message":"too many failed attempts: wait before trying again","retry_after_seconds":30}}
```

Wait `Retry-After` seconds, then try again. Each further failure after a lockout
doubles the next one, up to a cap.

| What is counted | Limit | First lockout | Cap |
| --- | --- | --- | --- |
| Failed logins from one address for one account | 5 in 15 min | 30 s | 15 min |
| Failed logins from one address, any accounts | 20 in 15 min | 30 s | 15 min |
| Failed logins for one account, from any address | 50 in 1 h | 60 s | 30 min |
| Invalid bearer tokens from one address | 20 in 5 min | 30 s | 15 min |

- A successful login clears the first counter. Only failures count: valid tokens and
  sessions are never throttled by their own use.
- A locked address can still use a browser session cookie; the token limit only
  applies to requests that send `Authorization: Bearer`.
- Unknown emails are counted exactly like real ones, so a lockout never reveals
  whether an account exists.
- Counters are kept in memory: a restart clears them. Behind a reverse proxy set
  `TRUST_PROXY=true`, or every client appears as the proxy's address and shares one
  limit.
- Lockouts are written to the audit log (`login.throttled`, `login.locked`).

## Limits

- **Plan size:** `MAX_BLOB_BYTES` (default 5 MiB); larger saves
  return `413 too_large`.
- **Versions:** every save keeps a version; there's no automatic purge yet.

See [README.md](README.md) for all configuration variables.

## Not implemented yet

Planned but **not** in the current server, and so not documented above: sharing and
roles (access lists, invites), registration, ownership transfer, deleting a plan,
restoring or purging versions, passkeys, password reset, and an audit endpoint.
`DELETE` appears in the CORS method list only for those future endpoints; today it
returns `405`/`404`.
