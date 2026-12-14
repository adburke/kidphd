# Railway setup

How staging and production run on Railway, and the one-time setup for task 0-01. This file covers how to set things up; `docs/design.md` explains why.

## How deploys work

- One Railway project with two environments, `staging` and `production`. Each has its own `app` service and its own Postgres.
- The `app` service builds from `Dockerfile` using `railway.json` (Dockerfile builder, health check on `GET /healthz`, restart on failure).
- Deploys come from GitHub through Railway's autodeploy with **Wait for CI** on. Railway deploys a commit only after the `CI` workflow (`.github/workflows/ci.yml`) passes on it. If CI fails, Railway skips the deploy.
  - `staging` tracks the `main` branch.
  - `production` tracks the `production` branch. To release, fast-forward it to a commit that already passed on staging:
    ```sh
    git push origin <commit>:production
    ```
- No deploy tokens are stored in GitHub, and CI does not need the Railway CLI.

## One-time setup

### 1. GitHub

1. Push this branch and merge it to `main`.
2. Create the `production` branch from `main`: `git push origin main:production`.
3. Protect `main` and `production`: require the `CI` checks to pass and block force pushes.

### 2. Railway project and environments

You need the Railway Pro plan, because volume backups require it.

1. Create a project. Rename its default environment to `production`, then add a `staging` environment. Duplicating `production` is fine at this point.
2. Make sure a project member has a GitHub account connected with access to `adburke/kidphd`. Autodeploy and Wait for CI need this.
3. In each environment, set up the `app` service:
   - Source: GitHub repo `adburke/kidphd`. Trigger branch: `main` for staging, `production` for production.
   - Settings, Deploy: turn on **Wait for CI**.
   - Variables: set `PORT=8080`. The app listens on `$PORT`, and setting it here means the port doesn't depend on what Railway injects.
   - Settings, Networking: generate a Railway domain in both environments, with target port `8080`. Don't point WorkOS, Stripe, Mux or Mailgun at production's generated domain. In task R-02, add production's custom domain and then remove its generated domain, so production answers on one hostname only.
   - Region: the US region shared by both services and both databases.
4. In each environment, add a Postgres service in the same region. Give `app` a reference variable `DATABASE_URL=${{Postgres.DATABASE_URL}}`, which task 0-02 starts using. Use the private network URL so traffic stays off the public internet.

### 3. Backups and point-in-time recovery (both environments)

Railway does not back up Postgres by default. In each Postgres service, open the **Backups** tab and:

1. **Volume backups:** turn on daily and weekly schedules, plus monthly for production.
2. **Point-in-time recovery:** turn it on. Railway archives WAL continuously to a storage bucket with pgBackRest. It has no separate fee; you pay for the bucket's storage and egress. A PITR restore creates a new sibling Postgres service rather than overwriting the current one, so a restore also means repointing `app`'s `DATABASE_URL`.
3. Note the WAL retention window you get for each environment.

The first restore drill is part of task 0-07 (staging), and the production drill is part of R-02. Record each drill's date and result here.

## Checking 0-01 is done

- [x] Merging to `main` runs CI and, once it passes, staging deploys and `GET /healthz` on the staging domain returns `ok`.
- [x] Pushing a commit to `production` deploys production the same way.
- [x] A commit with a failing check is skipped by Railway, not deployed.
- [x] Both Postgres services show volume backups scheduled and PITR on.

## Checking 0-03 is done

Once the 0-03 commit is deployed to staging, set `STAGING` to the staging domain, for example `STAGING=https://app-staging.up.railway.app`, and run:

```sh
# Cross-site form POST and cross-site htmx POST: both must print 403.
curl -s -o /dev/null -w '%{http_code}\n' -X POST -H 'Sec-Fetch-Site: cross-site' -H 'Origin: https://evil.example' -d a=1 "$STAGING/healthz"
curl -s -o /dev/null -w '%{http_code}\n' -X POST -H 'Sec-Fetch-Site: cross-site' -H 'Origin: https://evil.example' -H 'HX-Request: true' "$STAGING/healthz"

# Same-origin POST gets past the check to the router, which answers 405.
curl -s -o /dev/null -w '%{http_code}\n' -X POST -H 'Sec-Fetch-Site: same-origin' "$STAGING/healthz"

# HSTS is on every response.
curl -sI "$STAGING/healthz" | grep -i strict-transport-security

# Plain HTTP must not serve the app (expect a redirect to https, or no answer).
curl -sI "http://${STAGING#https://}/healthz" | head -1
```

Then check from a real browser. Save this as `xsite.html` anywhere outside the app, open it from disk (its origin is `null`, so it is cross-site), and submit. The page must show `Forbidden: cross-origin request`:

```html
<form method="post" action="https://app-staging.up.railway.app/healthz">
  <input name="a" value="1"><button>Cross-site POST</button>
</form>
```

Each rejection shows up in the staging logs as `cross-origin request rejected`.

- [x] Both curl POSTs print 403, and the same-origin POST prints 405.
- [x] HSTS header present; plain HTTP does not serve the app. Railway's edge answers it with a 301 to the same `https://` URL.
- [x] The browser form post is rejected with 403.

The design's further checks, that a cross-site htmx request from a real page is rejected and that `HX-Redirect` after sign-in works, need sign-in and come with 0-04.

## WorkOS setup (task 0-04)

WorkOS has a staging environment and a production environment. Railway staging uses WorkOS staging, and Railway production uses WorkOS production (set up in R-02). In the WorkOS dashboard, for the staging environment:

1. **Authentication methods:** turn on Email + one-time code (Magic Auth), Google OAuth and Microsoft OAuth. Leave passwords off.
2. **Redirects:** add `https://<staging domain>/auth/callback` as a redirect URI, plus `http://localhost:8080/auth/callback` for local work. Set the sign-out redirect to `https://<staging domain>/` (and `http://localhost:8080/`).
3. **MFA for staff:** under Authentication, Features, Multi-factor auth, choose **Optional**, not Required, because Required would apply to every customer. Then create an organization named `Staff`, add and verify the company's email domain on it, and require MFA for it. The app gives a staff session only to `is_staff` users on `STAFF_EMAIL_DOMAIN` (see `docs/design.md`, "Sign-in").
4. **API keys:** copy the client ID and an API key into the Railway variables below.

Staff accounts are flagged by hand for now; the users admin (task 1-14) adds a screen for it. After a staff member has signed in once:

```sql
update users set is_staff = true where email = '<staff email>';
```

They then sign out and in again to get a staff session.

## Checking 0-04 is done

On staging, with the variables below set:

- [ ] A customer address (for example a Gmail account) signs in by email code, then by Google, and both reach the same account: the home page shows the same email, and `select count(*) from users where email = '<address>'` returns 1.
- [ ] A staff address on `STAFF_EMAIL_DOMAIN` is asked to set up and enter an authenticator code, and the home page then says "staff". The `sessions` row has `is_staff_session = true` and expires 12 hours after sign-in.
- [ ] A staff-flagged account signing in with an address off that domain is not asked for MFA, and its home page does not say "staff".
- [ ] Sign out returns to the home page signed out, its `sessions` row is gone, and selecting Sign in again asks for credentials instead of signing straight back in.
- [ ] Cross-site checks deferred from 0-03: with a signed-in session, the `xsite.html` form above posting to `/signout` gets 403 and the session survives.

`HX-Redirect` after sign-in is checked in 0-07, once the base layout loads htmx.

## Environment variables

Secrets live only in Railway variables, set separately for each environment. Never commit or log them.

| Variable | Set by | Used from |
| --- | --- | --- |
| `PORT` | Railway variable, set to `8080` in each environment | 0-01 |
| `DATABASE_URL` | Reference to the environment's Postgres | 0-02 |
| `APP_BASE_URL` | The environment's public origin, such as `https://app-staging.up.railway.app`, with no path. The WorkOS redirect URI and the return address after sign-out are built from it | 0-04 |
| `WORKOS_CLIENT_ID` | WorkOS dashboard, API keys, for the matching WorkOS environment | 0-04 |
| `WORKOS_API_KEY` | WorkOS dashboard, API keys. Secret | 0-04 |
| `STAFF_EMAIL_DOMAIN` | The company's email domain, such as `example.com`, the one WorkOS requires MFA for | 0-04 |

Later tasks add the Mux, Stripe, Mailgun and R2 variables to this table. Set new variables in both environments before merging the task that needs them: the app refuses to start without them, so the deploy would fail its health check.

## Restore drills

| Date | Environment | Method | Result |
| --- | --- | --- | --- |
