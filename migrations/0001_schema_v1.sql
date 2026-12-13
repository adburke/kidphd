-- Schema v1: the seventeen tables from docs/design.md, "Data model".
--
-- memberships and entitlements are copied as written in the design doc; the
-- other tables carry the key columns the doc lists, plus ids and timestamps.
-- Times are timestamptz and stored in UTC. Nothing about entitlements, orders
-- or memberships is deleted: rows are revoked or removed instead.

create extension if not exists citext;

-- People and organizations ---------------------------------------------------

create table users (
  id               uuid primary key default gen_random_uuid(),
  email            citext not null unique,          -- verified email; case-insensitive
  name             text not null default '',
  auth_provider_id text unique,                     -- WorkOS user ID; null until first sign-in
  is_staff         boolean not null default false,
  created_at       timestamptz not null default now(),
  updated_at       timestamptz not null default now()
);

create table organizations (
  id                 uuid primary key default gen_random_uuid(),
  name               text not null,
  timezone           text not null,                 -- IANA name, e.g. America/New_York; checked by the app
  stripe_customer_id text unique,
  created_at         timestamptz not null default now(),
  updated_at         timestamptz not null default now()
);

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

-- Catalog --------------------------------------------------------------------

create table courses (
  id                   uuid primary key default gen_random_uuid(),
  slug                 text not null unique,
  title                text not null,
  description          text not null default '',
  consumer_access_days integer not null default 42 check (consumer_access_days > 0),
  org_access_days      integer not null default 42 check (org_access_days > 0),
  instructor_name      text not null default '',
  instructor_bio       text not null default '',
  poster_image_key     text,                        -- object storage key of the poster image
  status               text not null default 'draft' check (status in ('draft', 'published')),
  created_at           timestamptz not null default now(),
  updated_at           timestamptz not null default now()
);

create table lessons (
  id               uuid primary key default gen_random_uuid(),
  course_id        uuid not null references courses(id),
  position         integer not null check (position > 0),
  title            text not null,
  mux_asset_id     text unique,                     -- set by the video.asset.ready webhook
  mux_playback_id  text,
  duration_seconds integer check (duration_seconds >= 0),
  status           text not null default 'draft' check (status in ('draft', 'published')),
  created_at       timestamptz not null default now(),
  updated_at       timestamptz not null default now(),
  -- Deferred so a reorder can swap positions inside one transaction.
  constraint lessons_course_position unique (course_id, position) deferrable initially deferred,
  -- A lesson cannot be published before its video is ready.
  check (status <> 'published' or mux_playback_id is not null)
);

create table workbooks (
  id          uuid primary key default gen_random_uuid(),
  lesson_id   uuid not null unique references lessons(id),  -- one workbook per lesson
  title       text not null,
  storage_key text not null,                       -- R2 object key
  created_at  timestamptz not null default now(),
  updated_at  timestamptz not null default now()
);

create table products (
  id              uuid primary key default gen_random_uuid(),
  sku             text not null unique,
  name            text not null,
  stripe_price_id text unique,
  active          boolean not null default true,
  created_at      timestamptz not null default now(),
  updated_at      timestamptz not null default now()
);

-- Which course a product unlocks. One course per product today; the join
-- table lets a bundle unlock several later without a schema change.
create table product_courses (
  product_id uuid not null references products(id),
  course_id  uuid not null references courses(id),
  primary key (product_id, course_id)
);
create index product_courses_course on product_courses (course_id);

-- Orders and access ----------------------------------------------------------

create table orders (
  id                         uuid primary key default gen_random_uuid(),
  user_id                    uuid references users(id),          -- the buyer, or the person who paid for an org
  org_id                     uuid references organizations(id),  -- set for organization orders once the org exists
  channel                    text not null check (channel in ('consumer_checkout', 'org_checkout', 'org_invoice')),
  status                     text not null default 'pending'
                               check (status in ('pending', 'paid', 'refunded', 'canceled')),
  stripe_checkout_session_id text unique,
  stripe_payment_intent_id   text unique,
  stripe_invoice_id          text unique,
  stripe_customer_id         text,
  currency                   text not null default 'usd',
  amount_total_cents         bigint check (amount_total_cents >= 0),
  shipping_name              text,
  shipping_line1             text,
  shipping_line2             text,
  shipping_city              text,
  shipping_state             text,
  shipping_postal_code       text,
  shipping_country           text,                -- ISO 3166-1 alpha-2
  fulfillment_status         text not null default 'unfulfilled'
                               check (fulfillment_status in ('unfulfilled', 'shipped', 'delivered')),
  tracking_number            text,
  paid_at                    timestamptz,
  created_at                 timestamptz not null default now(),
  updated_at                 timestamptz not null default now(),
  check (user_id is not null or org_id is not null)
);
create index orders_user on orders (user_id);
create index orders_org on orders (org_id);

create table order_items (
  id                uuid primary key default gen_random_uuid(),
  order_id          uuid not null references orders(id),
  product_id        uuid not null references products(id),
  quantity          integer not null check (quantity > 0),
  unit_amount_cents bigint not null check (unit_amount_cents >= 0),
  created_at        timestamptz not null default now()
);
create index order_items_order on order_items (order_id);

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

-- A transferable code for one entitlement (phase 3).
create table redemption_codes (
  id            uuid primary key default gen_random_uuid(),
  code          text not null unique,
  product_id    uuid not null references products(id),
  order_item_id uuid references order_items(id),
  redeemed_by   uuid references users(id),
  redeemed_at   timestamptz,
  expires_at    timestamptz,
  created_at    timestamptz not null default now(),
  check ((redeemed_by is null) = (redeemed_at is null))
);

-- Viewing --------------------------------------------------------------------

create table lesson_progress (
  user_id          uuid not null references users(id),
  lesson_id        uuid not null references lessons(id),
  position_seconds integer not null default 0 check (position_seconds >= 0),
  watched_seconds  integer not null default 0 check (watched_seconds >= 0),
  completed_at     timestamptz,                    -- set once 90% has been watched
  updated_at       timestamptz not null default now(),
  primary key (user_id, lesson_id)
);
create index lesson_progress_lesson on lesson_progress (lesson_id);

-- One row each time playback tokens are issued.
create table playback_sessions (
  id             uuid primary key default gen_random_uuid(),
  user_id        uuid not null references users(id),
  lesson_id      uuid not null references lessons(id),
  entitlement_id uuid not null references entitlements(id),
  created_at     timestamptz not null default now()
);
create index playback_sessions_user on playback_sessions (user_id, created_at);

-- Operations -----------------------------------------------------------------

-- Every staff and org-admin change.
create table audit_log (
  id            bigint generated always as identity primary key,
  actor_user_id uuid references users(id),        -- null for system actions such as the daily job
  action        text not null,                    -- e.g. entitlement.adjust_dates
  target_type   text not null,                    -- e.g. entitlement
  target_id     text not null,
  detail        jsonb not null default '{}',      -- old and new values, reason
  created_at    timestamptz not null default now()
);
create index audit_log_target on audit_log (target_type, target_id, created_at);
create index audit_log_actor on audit_log (actor_user_id, created_at);

-- Stripe webhook events already processed, so each is handled once.
create table stripe_events (
  event_id     text primary key,
  type         text not null,
  processed_at timestamptz not null default now()
);

-- Server-side sign-in sessions.
create table sessions (
  id                bytea primary key check (octet_length(id) = 32),
  user_id           uuid not null references users(id),
  workos_session_id text not null,
  is_staff_session  boolean not null default false,
  created_at        timestamptz not null default now(),
  last_seen_at      timestamptz not null default now(),
  expires_at        timestamptz not null
);
create index sessions_user on sessions (user_id);
create index sessions_expires on sessions (expires_at);
