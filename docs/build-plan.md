# Build plan

Task list for the course platform, from `docs/design.md`. The shared build plan sheet is the schedule of record; this file is the working checklist for coding sessions.

How to use it:

- Work one task ID at a time, in order unless a task's dependencies allow otherwise.
- A task is done when its **Done when** check passes and `go vet`, `go test ./...`, `govulncheck ./...` and the htmx upgrade check pass.
- Tick the box when done. Tasks marked **Cut if late** are the first to drop if the schedule slips.
- Gate tasks (0-07, 1-21, 2-14, R-05) are checked by the developer, not marked done by Claude Code.

## Phase 0: Foundations (Dec 14 to Dec 27, 2026)

- [x] **0-01** Repository, Go module and CI (go vet, tests, govulncheck, htmx upgrade-check lint); Railway staging and production with Postgres backups and point-in-time recovery
  - Mon Dec 14, 2026, 1 work day.
  - Done when: Both environments deploy from CI; backups and PITR switched on.
- [x] **0-02** Migration runner and schema v1 (all 17 tables)
  - Tue Dec 15, 2026 to Wed Dec 16, 2026, 2 work days. Depends on 0-01.
  - Done when: Migrations apply cleanly to an empty database.
- [ ] **0-03** Sessions table and middleware; SameSite=Lax cookie, cross-origin protection, HSTS
  - Thu Dec 17, 2026, 1 work day. Depends on 0-02.
  - Done when: A cross-site POST is rejected on staging.
- [ ] **0-04** WorkOS AuthKit sign-in, callback and two-step sign-out; MFA for staff
  - Fri Dec 18, 2026, 1 work day. Depends on 0-03.
  - Done when: Staff sign in and out on staging.
- [ ] **0-05** Mux environments and signing key; RS256 token signing; Stripe test keys and webhook endpoint with event de-duplication
  - Mon Dec 21, 2026, 1 work day. Depends on 0-01.
  - Done when: Token and webhook signatures pass tests against vendor examples.
- [ ] **0-06** Mailgun domain (SPF, DKIM, DMARC), send function and delivery webhook; R2 bucket and hand-written presigned URLs
  - Tue Dec 22, 2026, 1 work day. Depends on 0-01.
  - Done when: Test invite delivered; presigned link downloads and expires.
- [ ] **0-07** Phase 0 exit: base layout with htmx 4.0.2 vendored, restore drill on staging
  - Wed Dec 23, 2026, 1 work day. Depends on 0-01 to 0-06.
  - Done when: Staff sign in on staging and a database restore succeeds.
## Phase 1: Watch (Dec 28, 2026 to Mar 28, 2027)

- [ ] **1-01** Admin shell: staff-only guard, layout, generic list helper and form helper
  - Mon Dec 28, 2026 to Wed Jan 6, 2027, 7 work days. Depends on 0-07.
  - Done when: A sample table lists, searches, edits and validates.
- [ ] **1-02** Audit log written for every staff action
  - Thu Jan 7, 2027, 1 work day. Depends on 1-01.
  - Done when: Each admin change leaves an audit_log row.
- [ ] **1-03** Products admin
  - Fri Jan 8, 2027 to Mon Jan 11, 2027, 2 work days. Depends on 1-01.
  - Done when: Staff create and edit a kit product linked to a course.
- [ ] **1-04** Courses admin, including consumer and organization access days
  - Tue Jan 12, 2027 to Wed Jan 13, 2027, 2 work days. Depends on 1-01.
  - Done when: Staff create a course with both default access lengths.
- [ ] **1-05** Lessons admin: Mux direct upload, asset-ready webhook, drag-and-drop ordering
  - Thu Jan 14, 2027 to Fri Jan 22, 2027, 6 work days. Depends on 1-04, 0-05.
  - Done when: An uploaded video becomes playable and lessons reorder.
- [ ] **1-06** Workbook upload to R2 and attach to lesson
  - Mon Jan 25, 2027 to Tue Jan 26, 2027, 2 work days. Depends on 1-05, 0-06.
  - Done when: Each lesson shows its workbook in admin.
- [ ] **1-07** Caption review and publish gating
  - Wed Jan 27, 2027 to Thu Jan 28, 2027, 2 work days. Depends on 1-05.
  - Done when: A lesson cannot publish before its video is ready.
- [ ] **1-08** Public catalog and course pages
  - Fri Jan 29, 2027 to Wed Feb 3, 2027, 4 work days. Depends on 1-04.
  - Done when: Courses browse and display without signing in.
- [ ] **1-09** Access check function and locked states
  - Thu Feb 4, 2027 to Fri Feb 5, 2027, 2 work days. Depends on 0-02.
  - Done when: Tests cover user, org member, pending, expired and revoked cases.
- [ ] **1-10** Lesson player: signed tokens, Mux Player, resume, progress saving, playback sessions
  - Mon Feb 8, 2027 to Mon Feb 15, 2027, 6 work days. Depends on 1-05, 1-09.
  - Done when: Playback resumes from the saved position.
- [ ] **1-11** Autoplay countdown and completion at 90%
  - Tue Feb 16, 2027 to Wed Feb 17, 2027, 2 work days. Depends on 1-10.
  - Done when: Next lesson autoplays and can be cancelled.
- [ ] **1-12** Workbook download through the access check
  - Thu Feb 18, 2027, 1 work day. Depends on 1-06, 1-09.
  - Done when: Link works only with access and expires after 5 minutes.
- [ ] **1-13** My courses page: active, pending with Activate, past orders
  - Fri Feb 19, 2027 to Mon Feb 22, 2027, 2 work days. Depends on 1-09.
  - Done when: Each entitlement state shows its correct action.
- [ ] **1-14** Users admin: search, entitlements, grant, revoke, adjust dates with reason, sign out
  - Tue Feb 23, 2027 to Mon Mar 1, 2027, 5 work days. Depends on 1-01, 1-09.
  - Done when: Date changes require a reason and are audited.
- [ ] **1-15** Organizations admin: create org and first admin, grant courses, activate
  - Tue Mar 2, 2027 to Thu Mar 4, 2027, 3 work days. Depends on 1-14.
  - Done when: Staff onboard an org in one sitting.
- [ ] **1-16** Invite flow: membership becomes active at first sign-in with the invited email
  - Fri Mar 5, 2027 to Mon Mar 8, 2027, 2 work days. Depends on 1-15, 0-06.
  - Done when: A forwarded invite grants nobody else access.
- [ ] **1-17** Org admin page: members, resend, remove, promote, invite status, Activate
  - Tue Mar 9, 2027 to Fri Mar 12, 2027, 4 work days. Depends on 1-16.
  - Done when: An org admin manages members without staff help.
- [ ] **1-18** CSV member import with preview
  - Mon Mar 15, 2027 to Wed Mar 17, 2027, 3 work days. Depends on 1-17. **Cut if late.**
  - Done when: Duplicates and bad addresses flagged before any invite.
- [ ] **1-19** Daily job: auto-activation after 60 days and session cleanup
  - Thu Mar 18, 2027, 1 work day. Depends on 1-09.
  - Done when: Job runs on Railway cron against staging.
- [ ] **1-20** Load launch content: 2 courses, 20 lessons, workbooks, captions reviewed
  - Fri Mar 19, 2027 to Wed Mar 24, 2027, 4 work days. Depends on 1-07. Owner: Customer team.
  - Done when: All 20 lessons published on staging.
- [ ] **1-21** Phase 1 exit: pilot school and comped consumer finish a course end to end
  - Thu Mar 25, 2027 to Fri Mar 26, 2027, 2 work days. Depends on 1-01 to 1-20.
  - Done when: Both complete a course with no workarounds.
## Phase 2: Sell (Mar 29 to May 30, 2027)

- [ ] **2-01** Consumer Stripe Checkout with shipping address; orders and order items
  - Mon Mar 29, 2027 to Fri Apr 2, 2027, 5 work days. Depends on 1-21.
  - Done when: A test card purchase creates an order.
- [ ] **2-02** Checkout webhook creates order and pending entitlement in one transaction
  - Mon Apr 5, 2027 to Wed Apr 7, 2027, 3 work days. Depends on 2-01.
  - Done when: Replaying the event creates nothing new.
- [ ] **2-03** Consumer activation and Extend access (later of now and current end)
  - Thu Apr 8, 2027 to Mon Apr 12, 2027, 3 work days. Depends on 2-02.
  - Done when: Repeat purchase extends from the current end date.
- [ ] **2-04** Order confirmation and activation emails; delivery status recorded
  - Tue Apr 13, 2027 to Thu Apr 15, 2027, 3 work days. Depends on 2-03.
  - Done when: Emails arrive and their status shows in admin.
- [ ] **2-05** Organization checkout by quantity
  - Fri Apr 16, 2027 to Tue Apr 20, 2027, 3 work days. Depends on 2-02.
  - Done when: A school pays by card for several kits.
- [ ] **2-06** Organization invoices through Stripe, paid webhook and mark-paid
  - Wed Apr 21, 2027 to Mon Apr 26, 2027, 4 work days. Depends on 2-05. **Cut if late.**
  - Done when: A paid invoice grants the org's course.
- [ ] **2-07** Refunds revoke the order's entitlements
  - Tue Apr 27, 2027 to Wed Apr 28, 2027, 2 work days. Depends on 2-02.
  - Done when: A full refund blocks playback on the next request.
- [ ] **2-08** Stripe Tax set up per the accountant's answer
  - Thu Apr 29, 2027, 1 work day. Depends on 2-01.
  - Done when: Checkout shows the correct tax.
- [ ] **2-09** Orders admin screen with link to the Stripe record
  - Fri Apr 30, 2027 to Tue May 4, 2027, 3 work days. Depends on 2-02.
  - Done when: Staff find any order and its payment status.
- [ ] **2-10** Core reports: activations, course and lesson completion, expiring access, with CSV export
  - Wed May 5, 2027 to Tue May 11, 2027, 5 work days. Depends on 1-10.
  - Done when: Each report matches a hand count on test data.
- [ ] **2-11** Further reports: active users, org activity, sharing signal
  - Wed May 12, 2027 to Fri May 14, 2027, 3 work days. Depends on 2-10. **Cut if late.**
  - Done when: Reports load in under 2 seconds on test data.
- [ ] **2-12** Privacy policy and terms pages; staff export and delete of a user's data
  - Mon May 17, 2027 to Tue May 18, 2027, 2 work days. Depends on 1-21.
  - Done when: Pages live; a user's data exports and deletes.
- [ ] **2-13** Accessibility pass: WCAG 2.1 AA, keyboard use, tagged workbook PDFs
  - Wed May 19, 2027 to Mon May 24, 2027, 4 work days. Depends on 1-10.
  - Done when: No blocking issues in an automated and manual check.
- [ ] **2-14** Phase 2 exit: card purchase activates and plays with no staff involvement
  - Tue May 25, 2027 to Wed May 26, 2027, 2 work days. Depends on 2-01 to 2-04.
  - Done when: An unassisted purchase reaches playback.
## Launch readiness (May 31 to Jun 14, 2027)

- [ ] **R-01** End-to-end test of every flow on staging
  - Tue Jun 1, 2027 to Fri Jun 4, 2027, 4 work days. Depends on 2-14.
  - Done when: All flows pass on staging.
- [ ] **R-02** Production setup: domain, HSTS, live Stripe, production Mux and Mailgun; restore drill on production
  - Mon Jun 7, 2027 to Tue Jun 8, 2027, 2 work days. Depends on R-01.
  - Done when: Production restore succeeds.
- [ ] **R-03** Final content check on production
  - Wed Jun 9, 2027, 1 work day. Depends on R-02. Owner: Customer team.
  - Done when: Every lesson plays and every workbook downloads.
- [ ] **R-04** Buffer for anything that slipped
  - Thu Jun 10, 2027 to Fri Jun 11, 2027, 2 work days. Depends on R-03.
  - Done when: Nothing left open.
- [ ] **R-05** Launch
  - Mon Jun 14, 2027, 1 work day. Depends on R-01 to R-04.
  - Done when: Site public.

## Decisions with deadlines

- [ ] Custom sign-in domain (WorkOS, $99 a month): decide by Fri Dec 18, 2026, before task 0-04.
- [ ] Sales tax registration: accountant's answer by Thu Apr 29, 2027, before task 2-08.
