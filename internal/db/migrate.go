package db

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// migrateLockID is the Postgres advisory lock key that keeps two replicas
// starting at once from applying the same migration twice.
const migrateLockID = 7_302_215_001

var migrationName = regexp.MustCompile(`^(\d+)_[a-z0-9_]+\.sql$`)

type migration struct {
	version  int
	name     string
	sql      []byte
	checksum []byte
}

// Migrate applies every migration in fsys that the database has not yet
// recorded, in version order, each in its own transaction. It refuses to run
// if an applied migration's file has changed since it was applied.
// It returns the names of the migrations it applied.
func Migrate(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) ([]string, error) {
	migs, err := loadMigrations(fsys)
	if err != nil {
		return nil, err
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate: acquire connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `select pg_advisory_lock($1)`, migrateLockID); err != nil {
		return nil, fmt.Errorf("migrate: take lock: %w", err)
	}
	defer func() {
		// Use a fresh context so the lock is released even if ctx was cancelled;
		// it is also released when the connection closes.
		_, _ = conn.Exec(context.WithoutCancel(ctx), `select pg_advisory_unlock($1)`, migrateLockID)
	}()

	if _, err := conn.Exec(ctx, `create table if not exists schema_migrations (
		version    integer primary key,
		name       text not null,
		checksum   bytea not null,
		applied_at timestamptz not null default now()
	)`); err != nil {
		return nil, fmt.Errorf("migrate: create schema_migrations: %w", err)
	}

	applied := map[int][]byte{}
	rows, err := conn.Query(ctx, `select version, checksum from schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("migrate: read schema_migrations: %w", err)
	}
	var v int
	var sum []byte
	if _, err := pgx.ForEachRow(rows, []any{&v, &sum}, func() error {
		applied[v] = slices.Clone(sum)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("migrate: read schema_migrations: %w", err)
	}

	var done []string
	for _, m := range migs {
		if sum, ok := applied[m.version]; ok {
			if !bytes.Equal(sum, m.checksum) {
				return done, fmt.Errorf("migrate: %s has changed since it was applied; add a new migration instead of editing it", m.name)
			}
			continue
		}
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			// No arguments, so pgx sends the file as one simple-protocol query
			// and multiple statements are allowed.
			if _, err := tx.Exec(ctx, string(m.sql)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx,
				`insert into schema_migrations (version, name, checksum) values ($1, $2, $3)`,
				m.version, m.name, m.checksum)
			return err
		})
		if err != nil {
			return done, fmt.Errorf("migrate: apply %s: %w", m.name, err)
		}
		done = append(done, m.name)
	}
	return done, nil
}

// loadMigrations reads and orders the .sql files in fsys. Every .sql file
// must be named NNNN_description.sql with a unique version number.
func loadMigrations(fsys fs.FS) ([]migration, error) {
	paths, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("migrate: list files: %w", err)
	}
	seen := map[int]string{}
	var migs []migration
	for _, p := range paths {
		match := migrationName.FindStringSubmatch(p)
		if match == nil {
			return nil, fmt.Errorf("migrate: %s: name must look like 0001_description.sql", p)
		}
		version, err := strconv.Atoi(match[1])
		if err != nil || version <= 0 {
			return nil, fmt.Errorf("migrate: %s: bad version number", p)
		}
		if other, dup := seen[version]; dup {
			return nil, fmt.Errorf("migrate: %s and %s share version %d", other, p, version)
		}
		seen[version] = p
		body, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, fmt.Errorf("migrate: read %s: %w", p, err)
		}
		sum := sha256.Sum256(body)
		migs = append(migs, migration{version: version, name: p, sql: body, checksum: sum[:]})
	}
	slices.SortFunc(migs, func(a, b migration) int { return a.version - b.version })
	return migs, nil
}
