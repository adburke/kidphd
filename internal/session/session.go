// Package session stores sign-in sessions in the Postgres sessions table.
//
// The browser holds only a random session ID (see docs/design.md, "Sessions").
// A session carries the user and the WorkOS session ID that sign-out needs;
// it never carries entitlements, which the access check reads on each request.
package session

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// Lifetime is how long a session lasts after its last use.
	Lifetime = 30 * 24 * time.Hour
	// StaffLifetime is how long a staff session lasts after sign-in. Use
	// does not extend it.
	StaffLifetime = 12 * time.Hour
	// touchInterval is the most often last_seen_at is written.
	touchInterval = time.Minute

	idBytes = 32
)

// ErrNotFound means the token names no live session: it is malformed, never
// existed, was signed out, or has expired.
var ErrNotFound = errors.New("session: not found")

// Session is one signed-in browser.
type Session struct {
	id []byte // never logged or exposed; the cookie holds its encoding

	UserID          string
	Email           string
	Name            string
	IsStaff         bool // the user's staff flag, read at load time
	WorkOSSessionID string
	IsStaffSession  bool
	LastSeenAt      time.Time
	ExpiresAt       time.Time

	// Refreshed is true when this load moved ExpiresAt, so the cookie
	// should be sent again with the new expiry.
	Refreshed bool
}

// Staff reports whether this session may use staff pages. Both must hold:
// the session was started as a staff session (the user was staff and signed
// in on the staff email domain, where WorkOS requires MFA), and the user is
// still flagged as staff now, so removing the flag takes effect at once.
func (s *Session) Staff() bool {
	return s != nil && s.IsStaffSession && s.IsStaff
}

// Store reads and writes sessions.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore returns a Store backed by pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Create starts a session for userID and returns it with the token for the
// cookie. A staff session lasts StaffLifetime from now; any other lasts
// Lifetime from its last use.
func (s *Store) Create(ctx context.Context, userID, workosSessionID string, staff bool) (*Session, string, error) {
	id := make([]byte, idBytes)
	if _, err := rand.Read(id); err != nil {
		return nil, "", fmt.Errorf("session: random id: %w", err)
	}
	lifetime := Lifetime
	if staff {
		lifetime = StaffLifetime
	}

	sess := &Session{id: id}
	err := s.pool.QueryRow(ctx, `
		with ins as (
		  insert into sessions (id, user_id, workos_session_id, is_staff_session, expires_at)
		  values ($1, $2, $3, $4, now() + $5 * interval '1 second')
		  returning user_id, workos_session_id, is_staff_session, last_seen_at, expires_at
		)
		select ins.user_id::text, u.email::text, u.name, u.is_staff,
		       ins.workos_session_id, ins.is_staff_session, ins.last_seen_at, ins.expires_at
		from ins join users u on u.id = ins.user_id`,
		id, userID, workosSessionID, staff, int64(lifetime/time.Second),
	).Scan(&sess.UserID, &sess.Email, &sess.Name, &sess.IsStaff,
		&sess.WorkOSSessionID, &sess.IsStaffSession, &sess.LastSeenAt, &sess.ExpiresAt)
	if err != nil {
		return nil, "", fmt.Errorf("session: create: %w", err)
	}
	sess.utc()
	return sess, encode(id), nil
}

// Load returns the live session named by token, or ErrNotFound. It refreshes
// last_seen_at at most once a minute, and on a non-staff session moves the
// expiry to Lifetime from now, setting Refreshed.
func (s *Store) Load(ctx context.Context, token string) (*Session, error) {
	id, ok := decode(token)
	if !ok {
		return nil, ErrNotFound
	}

	sess := &Session{id: id}
	err := s.pool.QueryRow(ctx, `
		select s.user_id::text, u.email::text, u.name, u.is_staff,
		       s.workos_session_id, s.is_staff_session, s.last_seen_at, s.expires_at
		from sessions s join users u on u.id = s.user_id
		where s.id = $1 and s.expires_at > now()`, id,
	).Scan(&sess.UserID, &sess.Email, &sess.Name, &sess.IsStaff,
		&sess.WorkOSSessionID, &sess.IsStaffSession, &sess.LastSeenAt, &sess.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("session: load: %w", err)
	}

	// The where clause makes this a no-op when another request touched the
	// session within the last minute, so concurrent requests write once.
	err = s.pool.QueryRow(ctx, `
		update sessions
		set last_seen_at = now(),
		    expires_at = case when is_staff_session then expires_at
		                      else now() + $2 * interval '1 second' end
		where id = $1
		  and expires_at > now()
		  and last_seen_at < now() - $3 * interval '1 second'
		returning last_seen_at, expires_at`,
		id, int64(Lifetime/time.Second), int64(touchInterval/time.Second),
	).Scan(&sess.LastSeenAt, &sess.ExpiresAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Touched recently; nothing to do.
	case err != nil:
		return nil, fmt.Errorf("session: touch: %w", err)
	default:
		sess.Refreshed = !sess.IsStaffSession
	}
	sess.utc()
	return sess, nil
}

// Delete ends the session named by token. Deleting a session that does not
// exist is not an error, so sign-out is safe to repeat.
func (s *Store) Delete(ctx context.Context, token string) error {
	id, ok := decode(token)
	if !ok {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `delete from sessions where id = $1`, id); err != nil {
		return fmt.Errorf("session: delete: %w", err)
	}
	return nil
}

// utc normalizes times to UTC; pgx returns timestamptz in the local zone.
func (s *Session) utc() {
	s.LastSeenAt = s.LastSeenAt.UTC()
	s.ExpiresAt = s.ExpiresAt.UTC()
}

// encode turns a session ID into its cookie value.
func encode(id []byte) string {
	return base64.RawURLEncoding.EncodeToString(id)
}

// decode turns a cookie value back into a session ID. It rejects anything
// that is not exactly idBytes long, before any database call.
func decode(token string) ([]byte, bool) {
	if len(token) != base64.RawURLEncoding.EncodedLen(idBytes) {
		return nil, false
	}
	id, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(id) != idBytes {
		return nil, false
	}
	return id, true
}

type ctxKey struct{}

// NewContext returns ctx carrying sess.
func NewContext(ctx context.Context, sess *Session) context.Context {
	return context.WithValue(ctx, ctxKey{}, sess)
}

// FromContext returns the request's session, or nil when nobody is signed in.
func FromContext(ctx context.Context) *Session {
	sess, _ := ctx.Value(ctxKey{}).(*Session)
	return sess
}
