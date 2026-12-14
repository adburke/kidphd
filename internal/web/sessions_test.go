package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/adburke/kidphd/internal/db"
	"github.com/adburke/kidphd/internal/dbtest"
	"github.com/adburke/kidphd/internal/session"
	"github.com/adburke/kidphd/migrations"
)

// probe answers with the signed-in user's email, or "anonymous".
var probe = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	if s := session.FromContext(r.Context()); s != nil {
		_, _ = w.Write([]byte(s.Email))
		return
	}
	_, _ = w.Write([]byte("anonymous"))
})

func requestWithCookie(token string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if token != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	}
	return r
}

// responseCookie returns the session cookie the response set, or nil.
func responseCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	return nil
}

func checkCookieAttributes(t *testing.T, c *http.Cookie) {
	t.Helper()
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
		t.Errorf("cookie attributes = %+v; want HttpOnly, Secure, SameSite=Lax, Path=/, no Domain", c)
	}
}

func TestNoCookieIsAnonymousWithoutDatabase(t *testing.T) {
	rec := httptest.NewRecorder()
	withSession(session.NewStore(nil), discard, probe).ServeHTTP(rec, requestWithCookie(""))
	if rec.Body.String() != "anonymous" || responseCookie(rec) != nil {
		t.Fatalf("body %q, cookie %v", rec.Body.String(), responseCookie(rec))
	}
}

func TestMalformedCookieIsClearedWithoutDatabase(t *testing.T) {
	rec := httptest.NewRecorder()
	withSession(session.NewStore(nil), discard, probe).ServeHTTP(rec, requestWithCookie("garbage"))
	if rec.Body.String() != "anonymous" {
		t.Fatalf("body = %q, want anonymous", rec.Body.String())
	}
	c := responseCookie(rec)
	if c == nil || c.MaxAge >= 0 {
		t.Fatalf("cookie = %v, want it cleared", c)
	}
	checkCookieAttributes(t, c)
}

// --- Tests against Postgres ---

type fixture struct {
	pool  *pgxpool.Pool
	store *session.Store
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	pool := dbtest.EmptyDB(t)
	if _, err := db.Migrate(context.Background(), pool, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return fixture{pool: pool, store: session.NewStore(pool)}
}

func (f fixture) signIn(t *testing.T, email string) string {
	t.Helper()
	ctx := context.Background()
	var userID string
	if err := f.pool.QueryRow(ctx,
		`insert into users (email) values ($1) returning id::text`, email).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	_, token, err := f.store.Create(ctx, userID, "w", false)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (f fixture) exec(t *testing.T, sql string) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql); err != nil {
		t.Fatal(err)
	}
}

func TestValidCookiePutsSessionOnRequest(t *testing.T) {
	f := newFixture(t)
	token := f.signIn(t, "parent@example.com")

	rec := httptest.NewRecorder()
	withSession(f.store, discard, probe).ServeHTTP(rec, requestWithCookie(token))
	if rec.Code != http.StatusOK || rec.Body.String() != "parent@example.com" {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
	}
	if c := responseCookie(rec); c != nil {
		t.Errorf("a fresh session re-sent its cookie: %v", c)
	}
}

func TestUnknownOrExpiredCookieIsClearedAndAnonymous(t *testing.T) {
	f := newFixture(t)
	token := f.signIn(t, "parent@example.com")
	f.exec(t, `update sessions set expires_at = now() - interval '1 second', last_seen_at = now() - interval '31 days', created_at = now() - interval '31 days'`)

	for name, tok := range map[string]string{"expired": token, "unknown": wellFormedToken} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			withSession(f.store, discard, probe).ServeHTTP(rec, requestWithCookie(tok))
			if rec.Body.String() != "anonymous" {
				t.Fatalf("body = %q, want anonymous", rec.Body.String())
			}
			c := responseCookie(rec)
			if c == nil || c.MaxAge >= 0 {
				t.Fatalf("cookie = %v, want it cleared", c)
			}
		})
	}
}

func TestSignedOutSessionNoLongerWorks(t *testing.T) {
	f := newFixture(t)
	token := f.signIn(t, "parent@example.com")
	if err := f.store.Delete(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	withSession(f.store, discard, probe).ServeHTTP(rec, requestWithCookie(token))
	if rec.Body.String() != "anonymous" {
		t.Fatalf("body = %q, want anonymous", rec.Body.String())
	}
}

func TestRefreshedSessionResendsCookie(t *testing.T) {
	f := newFixture(t)
	token := f.signIn(t, "parent@example.com")
	f.exec(t, `update sessions set last_seen_at = now() - interval '2 minutes'`)

	rec := httptest.NewRecorder()
	withSession(f.store, discard, probe).ServeHTTP(rec, requestWithCookie(token))
	c := responseCookie(rec)
	if c == nil {
		t.Fatal("refreshed session did not re-send its cookie")
	}
	checkCookieAttributes(t, c)
	if c.Value != token {
		t.Error("refresh changed the session token")
	}
	if d := time.Until(c.Expires); d < session.Lifetime-time.Minute || d > session.Lifetime+time.Minute {
		t.Errorf("cookie expires in %v, want about 30 days", d)
	}
}

func TestDatabaseErrorFailsClosed(t *testing.T) {
	f := newFixture(t)
	token := f.signIn(t, "parent@example.com")
	f.pool.Close()

	reached := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
	rec := httptest.NewRecorder()
	withSession(f.store, discard, next).ServeHTTP(rec, requestWithCookie(token))
	if rec.Code != http.StatusInternalServerError || reached {
		t.Fatalf("status %d, handler reached %v; want 500 and not reached", rec.Code, reached)
	}
	if responseCookie(rec) != nil {
		t.Error("a database error cleared the cookie")
	}
}

func TestFullHandlerLoadsSession(t *testing.T) {
	// The whole stack, as main wires it: a same-origin request with a
	// valid cookie reaches the router with the session attached.
	f := newFixture(t)
	token := f.signIn(t, "parent@example.com")
	r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	rec := httptest.NewRecorder()
	NewHandler(Deps{Sessions: f.store, Logger: discard}).ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}
