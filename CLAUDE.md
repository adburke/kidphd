# CLAUDE.md

A gated video course platform. Customers buy physical kits, and each kit unlocks one video course for a set number of days. Buyers are consumers and organizations such as schools. This is a server-rendered Go app with htmx, on Railway with Postgres.

## Read first

- `docs/design.md` is the technical design and the source of truth. Read the relevant section before changing the data model, the access check, auth, sessions, payments or email.
- `docs/build-plan.md` is the task list. Work on one task ID at a time.
- If a request conflicts with the design doc, stop and say so. Do not quietly change the design; propose the change to the doc first.

## Stack (decided; do not substitute)

- Go 1.27, standard library first: `net/http` and its ServeMux routing, `html/template`, `text/template`, `encoding/json`, `crypto/*`, `embed`.
- htmx 4.0.2, pinned and served from the app's own static files. This is htmx 4, not 2: see "htmx 4" below.
- Postgres through `github.com/jackc/pgx/v5` with plain SQL. No ORM and no query builder.
- Migrations are numbered SQL files under `migrations/`, embedded in the binary and applied at startup by the app's own small runner.
- Mux Player and Mux Uploader web components, served from the app's static files. No CDN scripts.
- No front-end framework, no Node build step, no CSS framework build.

## Dependencies

- Allowed third-party Go modules: `github.com/jackc/pgx/v5` and `github.com/stripe/stripe-go`. Nothing else.
- Do not add a module, front-end script or tool without asking first. If one is approved, add it with its reason to the Dependencies table in `docs/design.md`.
- WorkOS, Mux, Mailgun and Cloudflare R2 are called directly over HTTPS with `net/http`. Do not add their SDKs.
- Pin exact versions in `go.mod`.

## Rules that protect access and money

- One access-check function decides who may watch a course. Every lesson page, playback-token route and workbook route calls it. Never duplicate its logic or cache entitlements in the session.
- Every playback token and workbook link is created only after that check passes. Mux tokens are signed server-side with RS256; the signing key never reaches the browser.
- Every webhook (Stripe, Mux, Mailgun) verifies its signature before doing anything. Stripe events are recorded in `stripe_events` and processed once.
- An order and its entitlement are written in one database transaction.
- Nothing about entitlements, orders or memberships is hard-deleted. Use `revoked_at` or `removed_at`, and write every staff or org-admin change to `audit_log`.
- Times are stored in UTC. An entitlement's `ends_at` is exclusive.
- Sessions live in the Postgres `sessions` table. The cookie holds only a random session ID and is HttpOnly, Secure and SameSite=Lax.
- Wrap the router in `http.CrossOriginProtection`. Never change state on GET, HEAD or OPTIONS.
- Secrets come from environment variables only. Never commit them or log them.
- Hand-written security code (JWT signing, webhook signatures, R2 presigned URLs) is tested against the vendor's published examples.

## htmx 4

Most htmx examples online, and much of what you learned, are htmx 2. This project uses htmx 4, which differs in ways that break silently.

- Use the `htmx-guidance` skill whenever you write or change templates that use htmx, and the `htmx-debugging` skill when a request does not fire or a swap does not happen. Both are in `.claude/skills/` and come from the htmx team. `htmx-extension-authoring` is there too, but the app uses no extensions at launch.
- Inheritance is explicit. An attribute on a parent reaches its children only with `:inherited`, as in `hx-target:inherited="#output"`. Never turn on `implicitInheritance`.
- Every htmx endpoint returns HTML, never JSON.
- A failed form returns status 422 with the error HTML, and the form handles it with `hx-status:422`. htmx 4 swaps every 4xx and 5xx response by default, so give other error statuses explicit `hx-status` handling.
- Update several regions with `<hx-partial>` tags, not `hx-swap-oob`.
- Use a morph swap where form state must survive, such as the CSV preview; otherwise `innerHTML` or `outerHTML`.
- Add `hx-indicator` to anything that can be slow, with a short CSS delay so fast requests show no spinner.
- `hx-get` and `hx-delete` send no form data; add `hx-include="closest form"` when needed.
- Use htmx 4 names: events such as `htmx:after:swap` and `htmx:config:request`, `hx-disable` for disabling elements during a request, `hx-ignore` for what htmx 2 called `hx-disable`, and `hx-vals` instead of `hx-vars`.
- Server side: `HX-Request` is always `"true"` on htmx requests, and `HX-Request-Type` is `"partial"` or `"full"`. Choose a fragment or a full page from those. The triggering element arrives in `HX-Source`, not `HX-Trigger`. The response headers `HX-Redirect`, `HX-Location`, `HX-Retarget`, `HX-Reswap` and `HX-Trigger` work as before.
- Do not add an htmx extension, including `htmx-2-compat`, without asking. An approved one goes in the Dependencies table and the `extensions` whitelist.
- CI runs `npx htmx.org@4.0.2 upgrade-check` as a lint; fix whatever it flags rather than silencing it.

## Code conventions

- Handlers stay thin; business logic lives in packages that can be tested without HTTP.
- An htmx response is a named template fragment, chosen as described under "htmx 4".
- Return explicit errors. No panics in request handling.
- Use `context.Context` for every database and outbound call, with timeouts on outbound HTTP.
- Keep the app stateless: no in-memory state that would break with two replicas.
- `cmd/app` holds the web server and the daily job, run by a subcommand.

## Definition of done for a task

1. The task's **Done when** check in `docs/build-plan.md` passes.
2. `go vet ./...`, `go test ./...`, `govulncheck ./...` and the htmx upgrade check pass.
3. New behaviour has tests. Access, payments and webhook code needs tests for the failure cases too.
4. Tick the task's box in `docs/build-plan.md` and summarize what changed.
5. Do not mark gate tasks (0-07, 1-21, 2-14, R-05) done. The developer checks those.

## Ask before

- Adding any dependency.
- Changing the database schema in a way the design doc does not describe.
- Touching anything under "Rules that protect access and money" beyond what the current task needs.
- Deleting files or rewriting git history.
