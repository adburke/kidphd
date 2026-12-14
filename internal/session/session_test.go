package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/adburke/kidphd/internal/db"
	"github.com/adburke/kidphd/internal/dbtest"
	"github.com/adburke/kidphd/migrations"
)

// --- Tests that need no database ---

func TestDecodeRejectsMalformedTokens(t *testing.T) {
	good := encode(make([]byte, idBytes))
	if _, ok := decode(good); !ok {
		t.Fatalf("decode(%q) rejected a valid token", good)
	}
	for _, tok := range []string{
		"",
		"short",
		good[:len(good)-1],
		good + "A",
		strings.Repeat("!", len(good)),         // right length, not base64url
		strings.Repeat("A", len(good)-1) + "=", // padding is not allowed
	} {
		if _, ok := decode(tok); ok {
			t.Errorf("decode(%q) accepted a malformed token", tok)
		}
	}
}

func TestLoadRejectsMalformedTokenWithoutDatabase(t *testing.T) {
	// A nil pool would panic if Load reached the database.
	s := NewStore(nil)
	if _, err := s.Load(context.Background(), "not-a-token"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
	if err := s.Delete(context.Background(), "not-a-token"); err != nil {
		t.Fatalf("Delete of malformed token: %v", err)
	}
}

func TestContextRoundTrip(t *testing.T) {
	ctx := context.Background()
	if FromContext(ctx) != nil {
		t.Fatal("empty context returned a session")
	}
	sess := &Session{UserID: "u"}
	if got := FromContext(NewContext(ctx, sess)); got != sess {
		t.Fatalf("got %v, want %v", got, sess)
	}
}

// --- Tests against Postgres ---

func migratedDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := dbtest.EmptyDB(t)
	if _, err := db.Migrate(context.Background(), pool, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func newUser(t *testing.T, pool *pgxpool.Pool, email string, staff bool) string {
	t.Helper()
	var id string
	err := pool.QueryRow(context.Background(),
		`insert into users (email, name, is_staff) values ($1, 'Test User', $2) returning id::text`,
		email, staff).Scan(&id)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	return id
}

// age moves a session's timestamps back by d, as if d had passed.
func age(t *testing.T, pool *pgxpool.Pool, token string, d time.Duration) {
	t.Helper()
	id, _ := decode(token)
	_, err := pool.Exec(context.Background(), `
		update sessions
		set created_at = created_at - $2 * interval '1 second',
		    last_seen_at = last_seen_at - $2 * interval '1 second',
		    expires_at = expires_at - $2 * interval '1 second'
		where id = $1`, id, int64(d/time.Second))
	if err != nil {
		t.Fatalf("age session: %v", err)
	}
}

func within(got, want time.Time, slack time.Duration) bool {
	d := got.Sub(want)
	return d > -slack && d < slack
}

func TestCreateAndLoad(t *testing.T) {
	pool := migratedDB(t)
	ctx := context.Background()
	store := NewStore(pool)
	userID := newUser(t, pool, "Parent@Example.com", false)

	created, token, err := store.Create(ctx, userID, "session_workos_1", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 43 {
		t.Errorf("token length = %d, want 43 (32 bytes, base64url)", len(token))
	}
	if !within(created.ExpiresAt, time.Now().Add(Lifetime), time.Minute) {
		t.Errorf("ExpiresAt = %v, want about 30 days from now", created.ExpiresAt)
	}

	got, err := store.Load(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID != userID || got.Email != "Parent@Example.com" || got.Name != "Test User" ||
		got.WorkOSSessionID != "session_workos_1" || got.IsStaff || got.IsStaffSession {
		t.Errorf("loaded %+v", got)
	}
	if got.ExpiresAt.Location() != time.UTC {
		t.Errorf("ExpiresAt location = %v, want UTC", got.ExpiresAt.Location())
	}
	if got.Refreshed {
		t.Error("a load within a minute of creation refreshed the session")
	}

	// Each session gets its own ID.
	_, token2, err := store.Create(ctx, userID, "session_workos_2", false)
	if err != nil {
		t.Fatal(err)
	}
	if token2 == token {
		t.Fatal("two sessions share a token")
	}
}

func TestCreateFailsForUnknownUser(t *testing.T) {
	pool := migratedDB(t)
	_, _, err := NewStore(pool).Create(context.Background(),
		"00000000-0000-0000-0000-000000000000", "w", false)
	if err == nil {
		t.Fatal("want error for a user that does not exist")
	}
}

func TestLoadRejectsUnknownToken(t *testing.T) {
	pool := migratedDB(t)
	unknown := encode(make([]byte, idBytes))
	if _, err := NewStore(pool).Load(context.Background(), unknown); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

func TestLoadRefreshesAtMostOnceAMinute(t *testing.T) {
	pool := migratedDB(t)
	ctx := context.Background()
	store := NewStore(pool)
	_, token, err := store.Create(ctx, newUser(t, pool, "a@example.com", false), "w", false)
	if err != nil {
		t.Fatal(err)
	}

	// Ten days idle: the session is still live, and using it restarts
	// its 30 days.
	age(t, pool, token, 10*24*time.Hour)
	got, err := store.Load(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Refreshed {
		t.Error("an idle session was not refreshed")
	}
	if !within(got.LastSeenAt, time.Now(), time.Minute) {
		t.Errorf("LastSeenAt = %v, want now", got.LastSeenAt)
	}
	if !within(got.ExpiresAt, time.Now().Add(Lifetime), time.Minute) {
		t.Errorf("ExpiresAt = %v, want 30 days from now", got.ExpiresAt)
	}

	// A second load straight away writes nothing.
	again, err := store.Load(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if again.Refreshed || !again.LastSeenAt.Equal(got.LastSeenAt) {
		t.Errorf("second load within a minute refreshed: %+v", again)
	}
}

func TestLoadRejectsExpiredSession(t *testing.T) {
	pool := migratedDB(t)
	ctx := context.Background()
	store := NewStore(pool)
	_, token, err := store.Create(ctx, newUser(t, pool, "a@example.com", false), "w", false)
	if err != nil {
		t.Fatal(err)
	}
	age(t, pool, token, Lifetime+time.Second)
	if _, err := store.Load(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound for a session idle 30 days", err)
	}
}

func TestStaffSessionEndsTwelveHoursAfterSignIn(t *testing.T) {
	pool := migratedDB(t)
	ctx := context.Background()
	store := NewStore(pool)
	created, token, err := store.Create(ctx, newUser(t, pool, "staff@example.com", true), "w", true)
	if err != nil {
		t.Fatal(err)
	}
	if !created.IsStaffSession || !created.IsStaff {
		t.Errorf("created %+v, want a staff session for a staff user", created)
	}
	if !within(created.ExpiresAt, time.Now().Add(StaffLifetime), time.Minute) {
		t.Errorf("ExpiresAt = %v, want 12 hours from now", created.ExpiresAt)
	}

	// Use after 11 hours updates last_seen_at but does not extend the end.
	age(t, pool, token, 11*time.Hour)
	got, err := store.Load(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if got.Refreshed {
		t.Error("a staff session was extended")
	}
	if !within(got.ExpiresAt, time.Now().Add(time.Hour), time.Minute) {
		t.Errorf("ExpiresAt = %v, want 1 hour from now", got.ExpiresAt)
	}

	age(t, pool, token, time.Hour+time.Second)
	if _, err := store.Load(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound after 12 hours", err)
	}
}

func TestDeleteEndsOnlyThatSession(t *testing.T) {
	pool := migratedDB(t)
	ctx := context.Background()
	store := NewStore(pool)
	userID := newUser(t, pool, "a@example.com", false)
	_, laptop, err := store.Create(ctx, userID, "w1", false)
	if err != nil {
		t.Fatal(err)
	}
	_, phone, err := store.Create(ctx, userID, "w2", false)
	if err != nil {
		t.Fatal(err)
	}

	if err := store.Delete(ctx, laptop); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(ctx, laptop); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted session: got %v, want ErrNotFound", err)
	}
	if _, err := store.Load(ctx, phone); err != nil {
		t.Errorf("other session: %v", err)
	}
	// Repeating sign-out is harmless.
	if err := store.Delete(ctx, laptop); err != nil {
		t.Errorf("second delete: %v", err)
	}
}

func TestStaffNeedsStaffSessionAndFlag(t *testing.T) {
	tests := []struct {
		sess *Session
		want bool
	}{
		{nil, false},
		{&Session{}, false},
		{&Session{IsStaff: true}, false},        // staff user, ordinary session (not via MFA domain)
		{&Session{IsStaffSession: true}, false}, // staff flag removed since sign-in
		{&Session{IsStaff: true, IsStaffSession: true}, true},
	}
	for _, tt := range tests {
		if got := tt.sess.Staff(); got != tt.want {
			t.Errorf("%+v.Staff() = %v, want %v", tt.sess, got, tt.want)
		}
	}
}
