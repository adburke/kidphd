# Gated Video Course Platform: Technical Design

Oct 9, 2026 · @Aaron

## Summary

The platform sells physical kits, each paired with one video course, and gates each course behind date-based entitlements for consumers and organizations. It is a server-rendered Go app using htmx, on Railway with Postgres, Mux for video, Stripe for payments and object storage for workbooks.

| Area | Decision |
| --- | --- |
| Access | Date-based entitlements to a course, held by a user or an organization; no concurrency limit and no member cap |
| Product | A product is a kit type, sold in any quantity, that unlocks one course; no bundles at launch |
| Content | A course is a set of self-contained lessons, playable in any order, with a workbook PDF per lesson |
| Sign-in | Email, Google and Microsoft through WorkOS AuthKit; no SSO at launch |
| Org onboarding | Staff create the org and its first admin; the admin adds users by email or CSV |
| Payments | Stripe for consumers and self-serve organizations; invoices for organizations that need them |
| Activation | The access term starts when the buyer activates, not at purchase, so it does not run while the kit ships. Its length defaults from the course, separately for consumers and organizations. A repeat purchase extends from the current end date, and staff can adjust any date |
| Reporting | Internal metrics for staff first; reporting for org admins later |
| Hosting | Railway for the app and Postgres, Mux for video, Cloudflare R2 for workbooks, Mailgun for email |
| Access length | 42 days (6 weeks) by default for consumers and organizations; no renewal without a kit |
| Video quality | Mux Premium tier at 1080p |
| Team and schedule | One senior developer; launch about June 14, 2027 |
| App stack | Go, mostly the standard library, with html/template and htmx, with no separate front-end build |
| Sessions | Server-side sessions stored in Postgres; WorkOS is used for sign-in only |

Items I assumed without a decision from you are listed under Assumptions and open decisions at the end.

## Goals and non-goals

The launch goal is that a buyer can purchase a kit, start the course when it arrives, and watch without contacting staff.

**Goals**

- A cinematic viewing experience: a browsable catalog, course pages, a lesson player with resume and autoplay to the next lesson, and workbook downloads.
- Correct access: nobody without an active entitlement receives a playback token or a workbook link.
- Self-service for buyers: Stripe checkout, automatic entitlement, activation by the buyer.
- Self-service for org admins: they add and remove their own staff, and access follows the org's dates.
- Self-service for the internal team: build products and courses, upload lessons, attach workbooks, manage users and orgs, and review usage without engineering help.

**Non-goals at launch**

- Concurrency or device limits. Sharing is low risk because the kit is the product; revisit if the metrics show abuse.
- SSO (SAML, Clever, ClassLink).
- Bundles and discount codes.
- Renewing video access without buying a kit. Staff handle special requests by adjusting dates.
- Interactive quizzes. The review questionnaire is part of each lesson's video.
- Reporting for org admins.
- Student accounts or any student data.
- DRM and offline viewing.
- Native mobile apps. The site is responsive web only.
- Fulfillment and shipping tracking, which arrive in a later phase.

## Users and core flows

Four kinds of people use the system, and one account can hold more than one role.

| Role | Who | What they do |
| --- | --- | --- |
| Consumer | An adult who buys a kit for themselves | Buys, activates, watches, downloads workbooks |
| Org member | A teacher or other adult invited by an organization | Watches whatever the organization is entitled to |
| Org admin | The organization's contact | Adds and removes members, sees the org's products and dates |
| Staff | The customer's internal team | Manages products, courses, users, orgs, orders and reports |

A teacher can be an org member and also buy a kit personally; both entitlements sit on the same account.

**Consumer flow**

1. The buyer picks a kit on the site, signs in or creates an account, and pays through Stripe Checkout.
2. The paid order creates a pending entitlement on the buyer's account and sends a confirmation email.
3. The kit ships.
4. When the kit arrives, the buyer selects Activate from the email or their account page. The access term starts at that moment.
5. The buyer watches lessons in any order and downloads workbooks until the end date.

**Organization flow**

1. The organization pays through Stripe or by invoice.
2. Staff create the organization, its first admin and its courses. Each course starts as pending.
3. The admin receives an invite email and signs in. When the kits arrive, the admin or a staff member selects Activate, which starts the term.
4. The admin adds members by typing emails or uploading a CSV. Each member receives an invite.
5. Members sign in with the invited email and can watch at once.
6. Removing a member, or the org's end date passing, stops new playback at the next request.

## Architecture overview

The app decides who may watch and hands out short-lived links; video and workbooks then travel straight from Mux and R2 to the browser, never through our servers.

```text
Browser ──HTTPS──▶ Go app on Railway
                   (HTML pages and htmx fragments, access check,
                    signs Mux tokens and R2 links, Stripe and Mux webhooks)
                        │
                        ├──▶ Postgres on Railway  (users, orgs, access, progress, sessions)
                        ├──▶ Mux                  (encoding, storage, CDN)
                        ├──▶ WorkOS AuthKit       (email code, Google, Microsoft sign-in)
                        ├──▶ Stripe               (checkout and invoices)
                        ├──▶ Mailgun              (invites and order emails)
                        └──▶ Cloudflare R2        (workbook PDFs)

Mux ──video stream with a signed token──▶ Browser
R2  ──workbook download with a short-lived link──▶ Browser
```

Stripe and Mux also call back into the app with webhooks when a payment clears or a video finishes processing.

- **One deployable.** A single Go binary renders every page and holds the access logic, the webhooks and the admin area. The same binary runs the daily job when started with a subcommand, so there is no separate API, worker or front-end build.
- **Stateless.** The app keeps no state in memory. Sessions live in Postgres, so Railway can add replicas when traffic grows.
- **One scheduled job.** A daily Railway cron run handles automatic activation, session cleanup and, later, expiry reminders.
- **Two environments.** Staging and production each have their own Postgres, Mux environment and Stripe keys.
- **One US region.** This is enough because the heavy traffic, video and PDFs, is served from CDNs.

**Application stack**

| Layer | Choice | Notes |
| --- | --- | --- |
| Language and server | [Go](https://go.dev/) 1.27 with `net/http` | Current release is 1.27.5, from December 8, 2026 |
| Routing | `net/http` ServeMux | Method and path patterns are built in since Go 1.22 |
| Pages | `html/template` with [htmx](https://htmx.org/) 4.0.2, pinned | Each htmx fragment is a named template. The app reads and sets htmx headers directly, with no plugin, and templates follow the htmx 4 conventions below |
| Client script | A few small plain JavaScript files | Player progress, the autoplay countdown, and lesson reordering in admin |
| Player and upload | Mux Player and Mux Uploader web components | Served from the app's own static files; they need no framework |
| Database access | [pgx](https://pkg.go.dev/github.com%2Fjackc%2Fpgx%2Fv5) v5 with plain SQL | The entitlement query runs as written in this doc |
| Migrations | SQL files embedded in the binary and applied at startup | A small runner of about 50 lines; no migration library |
| Sign-in | WorkOS AuthKit, hosted sign-in page | A redirect, then one HTTPS call to the WorkOS API to exchange the code |
| Sessions | A Postgres table and a small middleware, hand-written | Random session IDs from `crypto/rand` |
| CSRF | `http.CrossOriginProtection`, built in since Go 1.25 | Backed by SameSite=Lax cookies, HTTPS only, and HSTS |
| Payments | Official `stripe-go` library | The one vendor library kept, because payments are where a subtle mistake costs most |
| Mux, WorkOS and Mailgun | Direct HTTPS calls with `net/http` and `encoding/json` | Webhook signatures checked with `crypto/hmac` |
| Mux playback tokens | RS256 signing with `crypto/rsa` | About 40 lines, tested against Mux's documented token format |
| Workbook links | Presigned R2 URLs, with AWS Signature V4 written by hand | About 80 lines; the fallback is a small S3 client |
| Email | Mailgun's HTTP API, called directly | Bodies rendered with `html/template` and `text/template` |

**Dependencies**

The app ships with two third-party Go modules. Everything else is the Go standard library or a front-end file served as is.

| Dependency | Purpose | Why it is not hand-written |
| --- | --- | --- |
| `github.com/jackc/pgx/v5` | Postgres driver | Go's standard library has no Postgres driver |
| `github.com/stripe/stripe-go` | Checkout, invoices, refunds and webhook verification | Payment code is where an error is most expensive |
| htmx 4.0.2 | Partial page updates | Front-end file, served from the app |
| Mux Player and Mux Uploader | Video playback and admin uploads | Front-end files, served from the app |
| A small drag-and-drop script | Lesson reordering in admin | Front-end file, served from the app |

- **Pinning.** `go.mod` pins exact module versions, and front-end files are copied into the repository rather than loaded from a CDN.
- **Adding a dependency.** A new one needs a written reason in this table.
- **Security.** `govulncheck` runs in CI against the code and both modules.
- **Go upgrades.** Each Go release is supported until two newer releases ship, about a year. Under the Go 1 compatibility promise, the yearly upgrade is a version change and a test run.

**htmx version and conventions.** The app uses [htmx 4](https://four.htmx.org/docs), pinned to 4.0.2. Version 4.0 shipped on August 28, 2026; npm still installs 2.x by default until early 2027, so the exact version is pinned and the file is kept in the repository. Starting on 4 means the templates never need a 2-to-4 migration.

Templates follow the htmx team's own `htmx-guidance` skill, which is kept in the repository for coding sessions along with `htmx-debugging`:

- **Explicit inheritance.** An attribute on a parent applies to its children only with `:inherited`, as in `hx-target:inherited`. Implicit inheritance stays off.
- **HTML, never JSON.** Every htmx endpoint returns an HTML fragment.
- **Validation errors return 422.** The server answers a failed form with status 422 and the error HTML, and the form routes it with `hx-status:422`. Other 4xx and 5xx responses get their own `hx-status` handling, because htmx 4 swaps them by default.
- **Several regions at once** use `<hx-partial>` tags rather than `hx-swap-oob`.
- **Morph swaps** where form state must survive, such as the CSV preview; `innerHTML` or `outerHTML` elsewhere.
- **Loading indicators** on anything slow, with `hx-indicator` and a short delay so fast requests show no spinner.
- **GET and DELETE send no form data** unless `hx-include` adds it.
- **Event names** use the htmx 4 form, such as `htmx:after:swap`, and the server identifies the triggering element by `HX-Source`.
- **No extensions at launch.** Any added later goes in the Dependencies table and the `extensions` whitelist.

htmx's checker (`npx htmx.org@4.0.2 upgrade-check`) runs in CI as a lint, to catch htmx 2 habits such as implicit inheritance or old event names.

## Data model

Postgres holds seventeen tables, and access depends on two of them: `memberships` and `entitlements`.

| Table | Holds | Key columns |
| --- | --- | --- |
| `users` | Every person with an account | `email` (unique, case-insensitive), `name`, `auth_provider_id`, `is_staff` |
| `organizations` | A school or other group buyer | `name`, `timezone`, `stripe_customer_id` |
| `memberships` | A user's place in an organization | `org_id`, `user_id`, `invited_email`, `role`, `status` |
| `courses` | A video course | `slug`, `title`, `description`, `consumer_access_days`, `org_access_days`, instructor name and bio, poster image, `status` |
| `lessons` | One video in a course | `course_id`, `position`, `title`, `mux_asset_id`, `mux_playback_id`, `duration_seconds`, `status` |
| `workbooks` | A PDF attached to a lesson | `lesson_id`, `title`, `storage_key` |
| `products` | A kit that can be sold | `sku`, `name`, `stripe_price_id`, `active` |
| `product_courses` | Which course a product unlocks | `product_id`, `course_id` |
| `orders` | A purchase | buyer user or org, `channel`, Stripe IDs, `status`, shipping address, `fulfillment_status` |
| `order_items` | A line on an order | `order_id`, `product_id`, `quantity`, `unit_amount_cents` |
| `entitlements` | The right to watch a course | See the definition below |
| `redemption_codes` | A transferable code for one entitlement (phase 3) | `code`, `product_id`, `order_item_id`, `redeemed_by`, `expires_at` |
| `lesson_progress` | Resume point and completion per user and lesson | `user_id`, `lesson_id`, `position_seconds`, `watched_seconds`, `completed_at` |
| `playback_sessions` | One row each time playback tokens are issued | `user_id`, `lesson_id`, `entitlement_id`, `created_at` |
| `audit_log` | Every staff and org-admin change | actor, action, target, detail, `created_at` |
| `stripe_events` | Webhook events already processed | `event_id`, `processed_at` |
| `sessions` | Server-side sign-in sessions | `id` (32 random bytes), `user_id`, `workos_session_id`, `is_staff_session`, `last_seen_at`, `expires_at` |

Each product maps to one course today. The `product_courses` join table costs nothing now and lets a bundle unlock several courses later without a schema change.

Entitlements point at the course, not the product. A product is only what is sold: a kit type with a price. Different kit sizes, or a later renewal product, can then grant the same course.

```sql
create table memberships (
  id            uuid primary key default gen_random_uuid(),
  org_id        uuid not null references organizations(id),
  user_id       uuid references users(id),        -- null until the invite is accepted
  invited_email citext not null,
  role          text not null check (role in ('admin', 'member')),
  status        text not null check (status in ('invited', 'active', 'removed')),
  invited_at    timestamptz not null default now(),
  accepted_at   timestamptz,
  removed_at    timestamptz,
  unique (org_id, invited_email)
);
create index memberships_active_user on memberships (user_id) where status = 'active';

create table entitlements (
  id            uuid primary key default gen_random_uuid(),
  user_id       uuid references users(id),
  org_id        uuid references organizations(id),
  course_id     uuid not null references courses(id),
  starts_at     timestamptz,                      -- null while pending activation
  ends_at       timestamptz,                      -- exclusive; set at activation
  source        text not null check (source in ('order', 'code', 'manual')),
  order_item_id uuid references order_items(id),  -- the purchase that granted it
  granted_by    uuid references users(id),
  revoked_at    timestamptz,
  created_at    timestamptz not null default now(),
  check ((user_id is null) <> (org_id is null)),  -- exactly one holder
  check ((starts_at is null) = (ends_at is null)),
  check (ends_at > starts_at)
);
create index entitlements_user on entitlements (user_id, course_id);
create index entitlements_org  on entitlements (org_id, course_id);
```

Rules the schema enforces:

- **One holder per entitlement.** Two foreign keys and a check mean each entitlement has exactly one holder, a user or an organization, and Postgres guarantees that holder exists.
- **Times are UTC, and the end is exclusive.** Access "through June 30" for an org in Eastern time is stored as July 1, 00:00 Eastern.
- **Pending means no start date.** An entitlement with a null `starts_at` grants nothing until it is activated.
- **Each order adds a row.** A repeat purchase creates its own entitlement, which starts where the current one ends, so the history of what was bought stays intact.
- **Nothing is deleted.** Removal and refund set `removed_at` or `revoked_at`, and every change is written to `audit_log`.

Staff can edit the start or end date of any entitlement to fix a problem. Each edit requires a reason, and `audit_log` records who made it and the old and new dates.

## Access check and playback token flow

A user receives playback tokens only after a request-time check finds an active entitlement for the lesson's course, held by the user or by an organization they belong to.

```sql
select e.id
from entitlements e
where e.course_id = $1                       -- the lesson's course
  and e.revoked_at is null
  and e.starts_at <= now() and now() < e.ends_at
  and (
    e.user_id = $2                           -- the signed-in user
    or e.org_id in (
      select org_id from memberships
      where user_id = $2 and status = 'active'
    )
  )
limit 1;
```

One server function runs this query. The lesson page, the token endpoint and the workbook endpoint all call it, so there is a single place to get access right.

**Playing a lesson**

1. The browser requests a lesson page, and the server reads the signed-in user from the session.
2. The server runs the access check for the lesson's course.
3. If the check fails, the page shows a locked state with the reason and the next step: buy, activate, renew, or contact the org admin.
4. If it passes, the server signs three Mux tokens for the lesson's playback ID (playback, thumbnail and storyboard) and records a `playback_sessions` row.
5. The page renders Mux Player with those tokens, and the video streams directly from Mux.
6. The player posts the current position to our API about every 15 seconds and on pause and end, which updates `lesson_progress`.
7. For autoplay, the browser loads the next lesson's page, which runs the check again.

**Workbooks** follow the same path: the check runs, then the server returns a presigned download link that expires after 5 minutes.

**Token rules**

- Every lesson asset uses a signed playback policy. Only course trailers are public.
- A token lasts for the lesson's duration plus 30 minutes, with a floor of 1 hour.
- If a token expires during a long pause, the player requests fresh tokens and resumes from the saved position.
- The Mux signing key lives in a server secret and never reaches the browser.

**What "immediate" cutoff means.** Removing a member or an entitlement lapsing blocks new tokens and new workbook links at once. A video already playing can continue until its token expires, so the longest overrun is one lesson plus 30 minutes.

## Purchase, activation and entitlements

Every paid order creates an entitlement automatically, and the access term starts when the buyer activates it, not when they pay.

An entitlement is pending until activated, active between its start and end, then expired. Staff or a refund can revoke it at any point.

| Path | Used by | How payment happens | What creates the entitlement |
| --- | --- | --- | --- |
| Consumer checkout | Consumers | Stripe Checkout, with the shipping address collected there | The `checkout.session.completed` webhook creates the order and a pending entitlement for the buyer |
| Org checkout | Organizations paying by card or bank debit | Stripe Checkout with a quantity of kits | The webhook creates the order. Staff create the org in phase 2; phase 3 creates it automatically |
| Org invoice | Organizations that need an invoice or purchase order | A Stripe invoice sent by staff, paid online or marked paid when a check arrives | The `invoice.paid` webhook, or the staff action that marks it paid |
| Manual grant | Staff | No payment: pilots, comps and support fixes | A staff action in admin, recorded in `audit_log` |

Keeping invoices in Stripe as well means one system holds every payment, whichever way an organization pays.

**Quantity is kits, not access.** An order can hold any number of kits of a product. Each order line creates one entitlement to the product's course: for the buyer, or for every member of the organization.

**Activation for consumers**

The purchase is already tied to the buyer's account, so the buyer does not type a code. The confirmation email and the account page both show an Activate button. Activating sets the start to now and the end to now plus the course's `consumer_access_days`.

Both course defaults start at 42 days (6 weeks) for every course, and staff can change them per course.

A pending entitlement activates automatically 60 days after the order, so access cannot stay unstarted forever. The email states that date.

**Repeat purchases extend access**

Buying more kits for a course the holder already has creates another pending entitlement. The same button applies it, labeled Extend access. The new term starts at the later of now and the current end date, so shipping time never costs days:

- **Access still running:** the new term is added after the current end date, whenever the button is pressed.
- **Access already ended:** the new term starts when the button is pressed, after the kit arrives.

Extending automatically at purchase would lose days whenever access has ended, or ends before the kit arrives. That is why extension stays a button. The rule is the same for consumers and organizations.

**Where a code still helps**

A typed code is only needed when the buyer is not the person who will watch, such as a gift or a second kit for someone else. The `redemption_codes` table covers that case: a code maps to one product and creates a pending entitlement for whoever redeems it. It is scheduled for phase 3.

**Activation for organizations**

An organization's entitlement starts as pending, the same as a consumer's. The org admin or a staff member selects Activate, which sets the start to now and the end to now plus the course's `org_access_days`. Dates are shown in the organization's timezone.

**Adjusting dates**

Staff can change the start or end of any entitlement, for a consumer or an organization, to fix a late shipment or another problem. The change needs a reason and is logged.

Access is not sold without a kit. A buyer who needs more time contacts the company, and staff extend the end date.

**Webhook handling**

- Verify the Stripe signature on every event.
- Record each event ID in `stripe_events` and skip any already seen, so a retried event cannot create a second entitlement.
- Write the order and the entitlement in one database transaction.
- A full refund sets `revoked_at` on the order's entitlements.

**Sales tax.** Kits are physical goods, so sales tax applies wherever the company is registered. Stripe Tax can calculate it at checkout; the company's accountant should confirm where to register.

## Auth and organization onboarding

Sign-in runs through WorkOS AuthKit, and after sign-in the app keeps its own sessions in Postgres. Our database stays the source of truth for organizations, memberships and entitlements.

**Sign-in**

- Email sign-in uses a 6-digit one-time code, not a password or a magic link. School mail scanners often open links before the recipient does, which uses up a magic link.
- Google and Microsoft sign-in cover most school staff without SSO.
- An account is identified by its verified email. Signing in by code, Google or Microsoft with the same verified email reaches the same account.
- Staff accounts must use multi-factor authentication. AuthKit cannot require MFA for single users and its tokens do not record whether MFA was used, so MFA is set to Optional in WorkOS and required by policy for the company's email domain (`STAFF_EMAIL_DOMAIN`). The app starts a staff session only for a user flagged `is_staff` who signs in with an address on that domain. A staff-flagged user who signs in with any other address gets an ordinary session, and admin pages require a staff session.

**Provider.** [WorkOS AuthKit](https://workos.com/pricing) runs sign-in: emailed codes, Google and Microsoft sign-in, and multi-factor authentication for staff. It is free up to 1 million users, and its flow is a redirect and a callback, which suits server-rendered pages. School SSO over SAML is a paid add-on, at $125 per connection, that can be switched on later.

The hosted sign-in page uses a WorkOS address unless the $99 custom domain is added; how that looks is checked in phase 0. Keeping organizations in our own tables means the provider can be swapped without touching access logic.

**Sign-in and sign-out flow**

1. The user selects Sign in, and the app redirects to the WorkOS hosted sign-in page.
2. The user signs in with an emailed code, Google or Microsoft. Staff also pass MFA.
3. WorkOS redirects back to the app's callback with a one-time code.
4. The app exchanges the code for the user's verified email and WorkOS IDs with one HTTPS call to the WorkOS API.
5. The app finds or creates the `users` row, activates any pending invite for that email, and creates a session row in Postgres.
6. The browser receives the session cookie, and every later request is checked against Postgres alone.
7. On sign-out the app deletes the session row, then redirects through the WorkOS logout URL so the WorkOS session ends too.

**Sessions**

Sessions are server-side and stored in Postgres. WorkOS handles sign-in only: after the callback the app creates its own session, and the browser holds just a random session ID in an HttpOnly, Secure, SameSite=Lax cookie.

- **Implementation.** A hand-written `sessions` table and a middleware of about 150 lines. The middleware reads the cookie, loads the session row, refreshes `last_seen_at` at most once a minute, and puts the user on the request. Sign-in creates the row; sign-out and staff sign-outs delete it.
- **Contents.** A session holds the user ID and the WorkOS session ID, which sign-out needs. Entitlements are never cached in it; the access check reads them on each request.
- **Lifetime.** Sessions last 30 days from last use. Staff sessions end after 12 hours.
- **Cleanup.** The daily cron job deletes expired rows.
- **Cost per request.** One lookup by primary key, on a request that already queries Postgres for the access check.

**What the app takes over from WorkOS**

Storing our own sessions means WorkOS is involved only at sign-in. Nothing at sign-in is lost, and three session features move to the app:

- **Session lifetime.** The session length and inactivity settings in the WorkOS dashboard no longer apply. The lifetimes above do.
- **Revocation.** Ending a session or removing a user in the WorkOS dashboard does not sign anyone out of the app. Staff sign a user out from our admin, which deletes that user's session rows.
- **Sign-out.** It needs both steps shown in the flow. Skipping the WorkOS step would let the user straight back in.

The WorkOS token's role and organization claims go unused, because roles, organizations and entitlements live in our tables. If SSO is added later, a teacher removed from a school's directory keeps their session until it expires, but removing the membership already blocks access on the next request.

**Phase 0 checks for auth**

- [ ] Confirm whether WorkOS sends an event when a session is revoked or a user is removed. If it does, a webhook handler deletes the matching session rows.
- [ ] Review the hosted sign-in page on its default WorkOS address before deciding on the custom domain.
- [ ] Test each hand-written security piece against the vendor's published examples: Mux token signing, the Mux and Mailgun webhook signatures, and R2 presigned URLs.
- [ ] Confirm on staging that cross-origin protection rejects a cross-site form post and a cross-site htmx request, and allows `HX-Redirect` after sign-in.
- [ ] Send a test invite through Mailgun's API and confirm that delivery webhooks arrive.

**Onboarding an organization**

1. Staff create the organization in admin: name, timezone, first admin's email, and its courses, each pending until activated.
2. The system emails the admin an invite.
3. The admin signs in with that email, and their membership becomes active with the admin role.
4. The admin adds members by typing emails or uploading a CSV with an `email` column and an optional `name` column.
5. The import shows a preview that flags duplicates and malformed addresses before any invite is sent.
6. Each member receives an invite, and their membership becomes active at first sign-in with the invited email.

**Managing members**

- Admins can resend an invite, remove a member, and promote another member to admin.
- Removing a member sets the membership to `removed`, and their next access check fails.
- An invite only works for the address it was sent to, so a forwarded invite gives nobody else access.
- There is no cap on the number of members in an organization.

**Email delivery**

The app sends its own email through [Mailgun](https://www.mailgun.com/pricing/), calling Mailgun's HTTP API directly. WorkOS sends the sign-in code emails.

| Email | Sent by | From address |
| --- | --- | --- |
| Sign-in codes | WorkOS | `access@workos-mail.com` by default |
| Organization invites | The app, through Mailgun | The company's domain |
| Order confirmation with the Activate button | The app, through Mailgun | The company's domain |
| Reminders: activation now, expiry in phase 3 | The app, through Mailgun | The company's domain |
| Payment receipts | Stripe | Stripe |

- **Sending domain.** It is set up in Mailgun with SPF, DKIM and DMARC.
- **Delivery status.** Mailgun keeps logs for one day on its lower plans, so the app records each message's status from Mailgun's webhooks. The org admin page shows that status for every invite.
- **Plan.** Mailgun's Basic plan, at $15 a month for 10,000 emails. The free plan allows 100 emails a day, which one school's CSV import can exceed.
- **Sending.** One function posts each message to Mailgun's API. In development it writes messages to the console instead, and tests capture them in memory.
- **Templates.** Each email has an HTML body from `html/template` and a plain-text body from `text/template`.

## Front end

The front end is server-rendered HTML from the Go app, with htmx 4 for partial updates and Mux Player for video. There is no separate front-end build.

| Page | Who can open it | What it shows |
| --- | --- | --- |
| Home and catalog | Everyone | Course cards with poster art and a short preview |
| Course page | Everyone | Trailer, instructor, lesson list, what is in the kit, and Buy or Continue watching |
| Lesson player | Entitled users | The video, the course's lesson list, the lesson's workbook, and the next lesson |
| My courses | Signed-in users | Active courses with end dates, pending courses with Activate, and past orders |
| Organization | Org admins | Members, invite status, CSV import, Activate for pending courses, and the org's products and dates |
| Admin | Staff | Covered in the next section |

Catalog and course pages are public so they can be found by search and can sell the kit. Only lesson video and workbooks are gated.

**Player behavior**

- Playback resumes from the saved position in `lesson_progress`.
- When a lesson ends, a 10-second countdown autoplays the next lesson, and the viewer can cancel it.
- Lessons are open in any order; nothing is locked behind an earlier lesson.
- A lesson counts as complete once 90% of it has been watched.
- Captions, playback speed and keyboard controls are available on every lesson.

**Locked states.** A signed-in user without access sees the course page with the reason and one action: buy, activate, renew, or ask their org admin.

**How each interactive part works without a front-end framework**

| Need | Approach |
| --- | --- |
| Video player | The server renders a `<mux-player>` tag carrying the signed tokens and the resume position |
| Saving progress | A short script posts the player's position every 15 seconds and on pause and end |
| Autoplay to the next lesson | A short script shows the countdown, then loads the next lesson's page |
| Member management and CSV preview | htmx swaps in the updated list, or morphs the preview so the form keeps its state |
| Form validation errors | The server answers 422 with the error HTML, and hx-status:422 swaps it into the form's error area |
| Video upload in admin | Mux Uploader sends the file straight to Mux |
| Lesson reordering in admin | Drag and drop with a small library, saved through an htmx request |
| Form protection | Go's built-in cross-origin protection rejects cross-site form and htmx posts; session cookies are SameSite=Lax |

## Admin tooling and internal reporting

Staff run the whole business from an admin area inside the same app, open only to accounts flagged as staff.

The admin screens are hand-built htmx pages in the same Go app. A generic list helper (sorting, search, paging) and a form helper (fields, validation, error display) cover the plain editing screens for products, courses and lessons.

| Area | What staff can do | Phase |
| --- | --- | --- |
| Products | Create and edit kit products, set the price, link the course | 1 |
| Courses and lessons | Create a course, set its default access lengths for consumers and organizations, add and reorder lessons, upload video, review captions, attach a workbook to each lesson, publish and unpublish | 1 |
| Users | Search, see a user's entitlements and progress, grant or revoke access, adjust start and end dates, sign the user out | 1 |
| Organizations | Create an org and its first admin, grant courses, activate them or adjust their dates, manage members | 1 |
| Orders | See orders and payment status, send invoices, open the matching Stripe record | 2 |
| Reporting | The metrics listed below, each with CSV export | 2 |
| Fulfillment | Shipping status, tracking numbers, and a packing export | 4 |

**Uploading a lesson**

1. Staff choose a video file on the lesson form.
2. The server asks Mux for a direct upload link, and the browser sends the file straight to Mux.
3. Mux processes the video and generates captions.
4. Mux's `video.asset.ready` webhook stores the asset ID, playback ID and duration on the lesson.
5. Staff review the captions, attach the workbook PDF, and publish. A lesson cannot be published before its video is ready.

**Internal reporting**

All usage metrics come from our own tables, so they are tied to named users and organizations. Mux Data is kept for playback quality only.

- Active users over the last 7 and 30 days.
- Purchases against activations, and the number of entitlements still pending.
- Starts and completions per course, and completion and drop-off per lesson.
- Per organization: invited against active members, and watch activity.
- Entitlements ending in the next 30 and 60 days, as a renewal list.
- Accounts with unusually many playback sessions, as an early sign of login sharing.

The `orders` table already carries a fulfillment status and tracking number, so the phase 4 fulfillment screens need no schema change.

## Security, privacy and accessibility

The design protects access with signed, short-lived links, holds no card data and no student data, and treats captions as a launch requirement.

**Security**

- Video uses signed playback only, with playback restricted to the site's own domain.
- Workbooks sit in a private bucket and are reached through 5-minute presigned links.
- Sessions are stored in Postgres. The browser holds only a random session ID in an HttpOnly, Secure cookie, and Go's built-in cross-origin protection rejects cross-site form and htmx posts. The site is HTTPS-only with HSTS, which that protection relies on.
- Stripe and Mux webhooks are verified by signature and processed once.
- Admin routes check the staff flag on the server, and staff sign in with multi-factor authentication.
- Secrets live in Railway environment variables, separate for staging and production.

**What is not protected.** Without DRM, a determined viewer can record or capture a stream. That is accepted, because the kit is what makes the course useful. Mux offers DRM at $100 a month plus $0.003 per play if this changes.

**Data and privacy**

- The system stores names, emails, shipping addresses, orders and watch progress.
- Stripe holds all card data.
- No student data is collected, and accounts are for adults.
- A privacy policy and terms of use are required before launch.
- Staff can export or delete a user's data on request.
- School districts may ask for a signed data privacy agreement even though no student data is involved.

**Backups**

Railway does not back up Postgres by default. Volume backups and point-in-time recovery are both switched on in phase 0, and a restore drill is part of that phase's exit.

**Accessibility**

- Every lesson ships with captions. Mux generates them at no charge, and staff review them before publishing.
- The site and player target WCAG 2.1 AA, including full keyboard operation.
- Workbook PDFs should be tagged so screen readers can read them.
- Schools may ask for an accessibility conformance report during purchasing.

## Running costs

Fixed running cost at launch is about $45 to $80 a month before Stripe fees, plus $99 if the custom sign-in domain is added. Video is about $1.35 of that on Mux's Premium tier, because the catalog is only 300 minutes: 2 courses of 10 lessons, at most 15 minutes each.

| Item | Rate | Estimate per month |
| --- | --- | --- |
| [Railway Pro](https://docs.railway.com/pricing/plans): app, Postgres and a staging copy | $20 plan that includes $20 of usage; RAM $10 per GB, CPU $20 per vCPU, volume $0.15 per GB | $30 to $60 |
| [Mux, Pay as you go](https://www.mux.com/pricing) | Billed on usage; the pricing page lists a $20 monthly usage credit on this plan | About $1.35, or $0 if the credit applies |
| [WorkOS AuthKit](https://workos.com/pricing) for sign-in | Free up to 1 million users; $99 for the optional custom sign-in domain | $0 or $99 |
| Cloudflare R2 for workbooks | Storage for PDFs only | Negligible |
| [Mailgun](https://www.mailgun.com/pricing/) for email | Basic plan with 10,000 emails a month; more are about $1.80 per 1,000 | $15 |
| Stripe | A fee per transaction, no monthly fee | Scales with sales |

**Mux Premium rates at 1080p**

| Charge | Rate |
| --- | --- |
| Encoding, once per video | $0.046875 per minute |
| Storage | $0.0045 per minute per month |
| Delivery | $0.0015 per minute, after the free monthly minutes |

Rates are from Mux's [pricing guide](https://www.mux.com/docs/pricing/video).

The first 100,000 delivery minutes each month are free on every plan, which is about 1,667 hours of viewing.

**Current catalog.** The 300 minutes cost $1.35 a month to store and about $14 once to encode.

**Viewing.** One course is at most 150 minutes, so the free delivery minutes cover about 666 complete viewings of a course each month. Beyond that, a complete viewing costs about $0.23.

**Growth.** Each new course of the same size adds about $0.68 a month in storage and about $7 once to encode.

## Phased delivery plan

With one developer starting phase 0 on December 14, 2026, launch lands about June 14, 2027: 24 weeks of build in three phases, then 2 weeks of launch readiness.

| Phase | Dates | Scope | Exit gate |
| --- | --- | --- | --- |
| 0: Foundations | Dec 14 to Dec 27, 2026 (2 weeks) | Railway environments, Postgres backups and PITR, schema v1, WorkOS sign-in and Postgres sessions, Mux and Stripe accounts, signing keys | Staff sign in on staging and a database restore drill passes |
| 1: Watch | Dec 28, 2026 to Mar 28, 2027 (13 weeks) | Staff admin for products, courses, lessons, workbooks; catalog and player; access check and tokens; manual grants; organizations, invites, CSV import | A pilot school and a comped consumer finish a course end to end |
| 2: Sell | Mar 29 to May 30, 2027 (9 weeks) | Stripe Checkout, orders, activation, emails, organization invoices, refunds; internal reporting; captions; privacy policy and terms | A card purchase activates and plays with no staff involvement |
| Launch readiness | May 31 to Jun 13, 2027 (2 weeks) | End-to-end testing, accessibility pass, restore drill, final content loaded | Public launch, about June 14, 2027 |
| 3: Self-serve | After launch | Org checkout that creates the org and admin automatically; expiry reminders; gift codes; org admin reporting | A school buys, onboards its teachers and watches without help |
| 4: Operations | After launch | Fulfillment and shipping status in admin; bundles and discounts; SSO and device limits only if needed | Staff track every order from payment to delivery in one place |

Phases 0 to 2 and launch readiness are the launch scope. Phases 3 and 4 follow real usage and can be reordered.

The dates are an estimate for one senior developer, and the 2 readiness weeks are the only buffer. Building in Go adds about 3 weeks of hand-built admin and form code, taken from what was a 5-week buffer. If the schedule slips, cut in this order:

1. Organization invoices in admin. Staff send them from the Stripe dashboard instead.
2. CSV import. Org admins type or paste emails at first.
3. Internal reporting beyond three reports: activations, course completion and expiring access.

## Assumptions and open decisions

Six assumptions were made to complete this draft, and two decisions still need an owner.

**Assumptions to confirm**

| Assumption | Change it if |
| --- | --- |
| A pending entitlement activates automatically 60 days after the order. | Kits can take longer than that to arrive, or buyers hold them as gifts |
| Consumers activate with a button; typed codes are only for gifts, in phase 3. | Kits are also sold through other shops, where a code is the only link to the buyer |
| Consumer accounts are for adults. | Minors will hold their own accounts, which brings children's privacy rules into scope |
| Email sign-in uses a one-time code, with no passwords. | Customers expect a password |
| Workbooks are stored on Cloudflare R2. | The company already uses AWS and prefers S3 |
| The site is responsive web only, and catalog pages are public. | A native app or a fully private catalog is required |

**Open decisions**

- [ ] Sign-in branding. Keep WorkOS addresses for the sign-in page and code emails, pay WorkOS $99 a month to put both on the product's own domain, or send only the code emails ourselves through Mailgun at no extra charge.
- [ ] Sales tax registration, confirmed with the company's accountant.
