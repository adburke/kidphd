package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/adburke/kidphd/migrations"
)

// The seventeen tables in docs/design.md, "Data model".
var schemaV1Tables = []string{
	"audit_log", "courses", "entitlements", "lesson_progress", "lessons",
	"memberships", "order_items", "orders", "organizations", "playback_sessions",
	"product_courses", "products", "redemption_codes", "sessions",
	"stripe_events", "users", "workbooks",
}

// --- Tests that need no database ---

func TestLoadMigrationsOrdersByVersion(t *testing.T) {
	fsys := fstest.MapFS{
		"0010_later.sql":  {Data: []byte("select 10")},
		"0002_second.sql": {Data: []byte("select 2")},
		"0001_first.sql":  {Data: []byte("select 1")},
		"migrations.go":   {Data: []byte("package migrations")},
	}
	migs, err := loadMigrations(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, m := range migs {
		got = append(got, m.version)
	}
	if want := []int{1, 2, 10}; !slices.Equal(got, want) {
		t.Fatalf("versions = %v, want %v", got, want)
	}
}

func TestLoadMigrationsRejectsBadNames(t *testing.T) {
	for _, name := range []string{"init.sql", "0001-init.sql", "0001_Init.sql", "0000_zero.sql"} {
		fsys := fstest.MapFS{name: {Data: []byte("select 1")}}
		if _, err := loadMigrations(fsys); err == nil {
			t.Errorf("%s: want error, got nil", name)
		}
	}
}

func TestLoadMigrationsRejectsDuplicateVersions(t *testing.T) {
	fsys := fstest.MapFS{
		"0001_a.sql": {Data: []byte("select 1")},
		"001_b.sql":  {Data: []byte("select 1")},
	}
	_, err := loadMigrations(fsys)
	if err == nil || !strings.Contains(err.Error(), "share version 1") {
		t.Fatalf("got %v, want duplicate-version error", err)
	}
}

func TestEmbeddedMigrationsLoad(t *testing.T) {
	migs, err := loadMigrations(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(migs) == 0 || migs[0].name != "0001_schema_v1.sql" {
		t.Fatalf("first embedded migration = %v, want 0001_schema_v1.sql", migs)
	}
}

func TestOpenRejectsMissingOrBadURL(t *testing.T) {
	ctx := context.Background()
	if _, err := Open(ctx, ""); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Errorf("empty URL: got %v", err)
	}
	_, err := Open(ctx, "postgres://user:s3cret@host:notaport/db")
	if err == nil {
		t.Fatal("bad URL: want error, got nil")
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error leaks the password: %v", err)
	}
}

// --- Tests against Postgres ---

// emptyDB creates a new, empty database on the server at TEST_DATABASE_URL
// and drops it when the test ends. Without TEST_DATABASE_URL the test is
// skipped locally and fails in CI, so CI cannot silently skip it.
func emptyDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_DATABASE_URL must be set in CI")
		}
		t.Skip("TEST_DATABASE_URL not set; skipping Postgres test")
	}
	ctx := context.Background()

	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect to TEST_DATABASE_URL: %v", err)
	}
	t.Cleanup(func() { admin.Close(context.Background()) })

	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "kidphd_test_" + hex.EncodeToString(b)
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}

	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "drop database if exists "+name+" with (force)")
	})
	return pool
}

func TestMigrateAppliesSchemaV1ToEmptyDatabase(t *testing.T) {
	pool := emptyDB(t)
	ctx := context.Background()

	applied, err := Migrate(ctx, pool, migrations.FS)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if len(applied) == 0 || applied[0] != "0001_schema_v1.sql" {
		t.Fatalf("applied = %v", applied)
	}

	rows, err := pool.Query(ctx, `select table_name from information_schema.tables
		where table_schema = 'public' and table_name <> 'schema_migrations'
		order by table_name`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tables, schemaV1Tables) {
		t.Fatalf("tables =\n%v\nwant\n%v", tables, schemaV1Tables)
	}

	// Running again applies nothing.
	again, err := Migrate(ctx, pool, migrations.FS)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second Migrate applied %v, want nothing", again)
	}
}

func TestMigrateRefusesEditedMigration(t *testing.T) {
	pool := emptyDB(t)
	ctx := context.Background()

	fsys := fstest.MapFS{"0001_t.sql": {Data: []byte("create table t (id int);")}}
	if _, err := Migrate(ctx, pool, fsys); err != nil {
		t.Fatal(err)
	}
	fsys["0001_t.sql"] = &fstest.MapFile{Data: []byte("create table t (id bigint);")}
	_, err := Migrate(ctx, pool, fsys)
	if err == nil || !strings.Contains(err.Error(), "has changed") {
		t.Fatalf("got %v, want changed-migration error", err)
	}
}

func TestMigrateRollsBackAFailedMigration(t *testing.T) {
	pool := emptyDB(t)
	ctx := context.Background()

	fsys := fstest.MapFS{
		"0001_ok.sql":  {Data: []byte("create table ok (id int);")},
		"0002_bad.sql": {Data: []byte("create table half (id int); select no_such_function();")},
	}
	applied, err := Migrate(ctx, pool, fsys)
	if err == nil {
		t.Fatal("want error from bad migration")
	}
	if !slices.Equal(applied, []string{"0001_ok.sql"}) {
		t.Fatalf("applied = %v, want only 0001_ok.sql", applied)
	}
	var halfExists bool
	if err := pool.QueryRow(ctx, `select to_regclass('half') is not null`).Scan(&halfExists); err != nil {
		t.Fatal(err)
	}
	if halfExists {
		t.Fatal("failed migration left table half behind")
	}
	var recorded int
	if err := pool.QueryRow(ctx, `select count(*) from schema_migrations where version = 2`).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded != 0 {
		t.Fatal("failed migration was recorded as applied")
	}
}

func TestMigrateConcurrentStartsApplyOnce(t *testing.T) {
	pool := emptyDB(t)
	ctx := context.Background()

	const replicas = 4
	var wg sync.WaitGroup
	results := make([][]string, replicas)
	errs := make([]error, replicas)
	for i := range replicas {
		wg.Go(func() { results[i], errs[i] = Migrate(ctx, pool, migrations.FS) })
	}
	wg.Wait()

	total := 0
	for i := range replicas {
		if errs[i] != nil {
			t.Fatalf("replica %d: %v", i, errs[i])
		}
		total += len(results[i])
	}
	migs, _ := loadMigrations(migrations.FS)
	if total != len(migs) {
		t.Fatalf("migrations applied %d times in total, want %d", total, len(migs))
	}
}

// TestSchemaV1Rules checks the rules docs/design.md says the schema enforces.
func TestSchemaV1Rules(t *testing.T) {
	pool := emptyDB(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}

	var userID, orgID, courseID, lessonID string
	mustScan(t, pool.QueryRow(ctx, `insert into users (email) values ('Teacher@Example.com') returning id`), &userID)
	mustScan(t, pool.QueryRow(ctx, `insert into organizations (name, timezone) values ('School', 'America/New_York') returning id`), &orgID)
	mustScan(t, pool.QueryRow(ctx, `insert into courses (slug, title) values ('c', 'Course') returning id`), &courseID)
	mustScan(t, pool.QueryRow(ctx, `insert into lessons (course_id, position, title) values ($1, 1, 'L1') returning id`, courseID), &lessonID)

	var days int
	mustScan(t, pool.QueryRow(ctx, `select consumer_access_days + org_access_days from courses where id = $1`, courseID), &days)
	if days != 84 {
		t.Errorf("default access days sum = %d, want 42 + 42", days)
	}

	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 42)

	cases := []struct {
		name    string
		sql     string
		args    []any
		wantErr string // Postgres error code, or "" for success
	}{
		{"email is unique ignoring case",
			`insert into users (email) values ('teacher@example.COM')`, nil, "23505"},
		{"entitlement held by a user",
			`insert into entitlements (user_id, course_id, starts_at, ends_at, source) values ($1, $2, $3, $4, 'manual')`,
			[]any{userID, courseID, start, end}, ""},
		{"pending entitlement has no dates",
			`insert into entitlements (org_id, course_id, source) values ($1, $2, 'manual')`,
			[]any{orgID, courseID}, ""},
		{"entitlement with two holders",
			`insert into entitlements (user_id, org_id, course_id, source) values ($1, $2, $3, 'manual')`,
			[]any{userID, orgID, courseID}, "23514"},
		{"entitlement with no holder",
			`insert into entitlements (course_id, source) values ($1, 'manual')`,
			[]any{courseID}, "23514"},
		{"entitlement with start but no end",
			`insert into entitlements (user_id, course_id, starts_at, source) values ($1, $2, $3, 'manual')`,
			[]any{userID, courseID, start}, "23514"},
		{"entitlement ending before it starts",
			`insert into entitlements (user_id, course_id, starts_at, ends_at, source) values ($1, $2, $3, $4, 'manual')`,
			[]any{userID, courseID, end, start}, "23514"},
		{"entitlement ending as it starts",
			`insert into entitlements (user_id, course_id, starts_at, ends_at, source) values ($1, $2, $3, $3, 'manual')`,
			[]any{userID, courseID, start}, "23514"},
		{"entitlement with unknown source",
			`insert into entitlements (user_id, course_id, source) values ($1, $2, 'gift')`,
			[]any{userID, courseID}, "23514"},
		{"membership invite",
			`insert into memberships (org_id, invited_email, role, status) values ($1, 'a@example.com', 'member', 'invited')`,
			[]any{orgID}, ""},
		{"membership invited twice ignoring case",
			`insert into memberships (org_id, invited_email, role, status) values ($1, 'A@example.com', 'member', 'invited')`,
			[]any{orgID}, "23505"},
		{"membership with unknown role",
			`insert into memberships (org_id, invited_email, role, status) values ($1, 'b@example.com', 'owner', 'invited')`,
			[]any{orgID}, "23514"},
		{"lesson published before its video is ready",
			`update lessons set status = 'published' where id = $1`,
			[]any{lessonID}, "23514"},
		{"lesson published once its video is ready",
			`update lessons set mux_playback_id = 'pb', status = 'published' where id = $1`,
			[]any{lessonID}, ""},
		{"course with zero access days",
			`insert into courses (slug, title, consumer_access_days) values ('z', 'Z', 0)`, nil, "23514"},
		{"session id shorter than 32 bytes",
			`insert into sessions (id, user_id, workos_session_id, expires_at) values ('\x00ff', $1, 'ws', now())`,
			[]any{userID}, "23514"},
		{"order with no buyer",
			`insert into orders (channel) values ('consumer_checkout')`, nil, "23514"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tc.sql, tc.args...)
			var pgErr *pgconn.PgError
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("want success, got %v", err)
			case tc.wantErr != "" && err == nil:
				t.Fatalf("want error %s, got success", tc.wantErr)
			case tc.wantErr != "" && (!errors.As(err, &pgErr) || pgErr.Code != tc.wantErr):
				t.Fatalf("want error %s, got %v", tc.wantErr, err)
			}
		})
	}

	// Reordering two lessons in one transaction works because the position
	// constraint is deferred.
	var lesson2 string
	mustScan(t, pool.QueryRow(ctx, `insert into lessons (course_id, position, title) values ($1, 2, 'L2') returning id`, courseID), &lesson2)
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update lessons set position = 2 where id = $1`, lessonID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `update lessons set position = 1 where id = $1`, lesson2)
		return err
	})
	if err != nil {
		t.Fatalf("swap lesson positions: %v", err)
	}
}

func mustScan(t *testing.T, row pgx.Row, dest ...any) {
	t.Helper()
	if err := row.Scan(dest...); err != nil {
		t.Fatal(err)
	}
}
