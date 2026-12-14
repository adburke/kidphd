# Local development

How to run and test the app on a Mac. This file covers the local setup; `docs/ops/railway.md` covers staging and production, and `docs/design.md` explains why things are built the way they are. Update this file as tasks add services and settings.

## Postgres

Local Postgres matches staging, production and CI: **Postgres 18**. When Railway moves to a new major version, change the version here, in `.github/workflows/ci.yml`, and in your local install.

### Install and run

```sh
brew install postgresql@18
brew services start postgresql@18   # starts now and at every login
pg_isready                          # "accepting connections" when it is up
```

To stop it, and keep it from starting at login: `brew services stop postgresql@18`.

Homebrew creates a superuser role named after your macOS user, with no password, listening on `localhost:5432`. There is no `postgres` role unless you create one.

### Databases

| Database | Used by | Created by |
| --- | --- | --- |
| `kidphd_dev` | The app when you run it locally | `createdb kidphd_dev`, once |
| `kidphd_test_<random>` | One per database test; dropped when the test ends | The tests themselves |

Connect with `psql -d kidphd_dev`. Useful commands there: `\dt` lists tables, `\d entitlements` describes one, and `select * from schema_migrations;` shows which migrations have been applied.

## Running the app

The app applies any pending migrations when it starts, then serves on `$PORT`.

```sh
DATABASE_URL='postgres://localhost:5432/kidphd_dev?sslmode=disable' \
PORT=8080 \
APP_BASE_URL=http://localhost:8080 \
WORKOS_CLIENT_ID=client_... \
WORKOS_API_KEY=sk_test_... \
STAFF_EMAIL_DOMAIN=example.com \
go run ./cmd/app serve
```

The app refuses to start if any of these is missing, and names the missing ones. Use the WorkOS **staging** environment's keys, which accept `http://localhost:8080/auth/callback` as a redirect URI (see `docs/ops/railway.md`, "WorkOS setup").

Check it with `curl localhost:8080/healthz`, which returns `ok`.

### Sessions and cookies

The session cookie is `__Host-session`: HttpOnly, Secure and SameSite=Lax. Browsers accept Secure cookies on `http://localhost` (Chrome and Firefox do; Safari does not), so develop sign-in in Chrome or Firefox at `http://localhost:8080`, not `127.0.0.1` or a LAN address.

Every response sends HSTS. Browsers ignore it over plain HTTP, so it does not affect local work.

Unsafe requests (POST, PUT, PATCH, DELETE) from another origin are rejected with 403 by Go's cross-origin protection. Requests from `curl` carry no browser headers and pass; to imitate a cross-site browser request, add `-H 'Sec-Fetch-Site: cross-site'`.

### Environment variables

| Variable | Local value | Since |
| --- | --- | --- |
| `DATABASE_URL` | `postgres://localhost:5432/kidphd_dev?sslmode=disable` | 0-02 |
| `PORT` | `8080` | 0-01 |
| `APP_BASE_URL` | `http://localhost:8080` | 0-04 |
| `WORKOS_CLIENT_ID` | WorkOS staging environment's client ID | 0-04 |
| `WORKOS_API_KEY` | WorkOS staging environment's API key (`sk_test_...`) | 0-04 |
| `STAFF_EMAIL_DOMAIN` | The company's email domain | 0-04 |

Later tasks add the Mux, Stripe, Mailgun and R2 variables here, with test or sandbox values only. Never put production secrets in a local shell or file.

## Running the tests

```sh
TEST_DATABASE_URL='postgres://localhost:5432/postgres?sslmode=disable' go test ./...
```

- `TEST_DATABASE_URL` must name a role that can create databases. Each database test creates its own empty database on that server and drops it afterwards, so tests never touch `kidphd_dev`.
- Without `TEST_DATABASE_URL`, the database tests are skipped locally. In CI they fail instead, so they cannot be skipped there by accident.
- Never point `TEST_DATABASE_URL` at staging or production.

### The full check before marking a task done

These are the same checks CI runs (see `CLAUDE.md`, "Definition of done"):

```sh
gofmt -l .                                        # prints nothing when formatted
go vet ./...
TEST_DATABASE_URL='postgres://localhost:5432/postgres?sslmode=disable' go test -race ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
npx --yes htmx.org@4.0.2 upgrade-check --no-color --ext .tmpl --ext .gohtml .
```

## Migrations

- Migrations are numbered files in `migrations/`, such as `0002_add_email_messages.sql`. They are embedded in the binary and applied in order at startup, each in its own transaction.
- **Never edit a migration once it has been applied anywhere shared** (staging or production). The app refuses to start if an applied file has changed. Add a new migration instead.
- Editing a migration that has only been applied locally is fine: reset `kidphd_dev` (below) and start the app again.

### Reset the dev database

```sh
dropdb kidphd_dev && createdb kidphd_dev
```

The next app start applies every migration to the empty database.

## Troubleshooting

| Symptom | Cause and fix |
| --- | --- |
| `pg_isready` says `no response` | The server is not running: `brew services start postgresql@18`. If it still fails, check `brew services info postgresql@18` and the log in `/opt/homebrew/var/log/`. |
| `migrate: 0001_... has changed since it was applied` | A migration was edited after it ran on this database. Locally, reset `kidphd_dev`. Never do this on staging or production; add a new migration instead. |
| `role "postgres" does not exist` | Homebrew's role is your macOS user name. Leave the user out of the URL, as in the examples above. |
| `listen on port 8080: address already in use` | Another process holds the port. Use another `PORT`, or find it with `lsof -i :8080`. |
| Database tests show `SKIP` | `TEST_DATABASE_URL` is not set in that shell. |
