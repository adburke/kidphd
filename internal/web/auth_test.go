package web

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/adburke/kidphd/internal/auth"
	"github.com/adburke/kidphd/internal/session"
	"github.com/adburke/kidphd/internal/workos"
)

const testBaseURL = "https://app.example"

// fakeWorkOS answers the authenticate call with status and body.
type fakeWorkOS struct {
	srv    *httptest.Server
	calls  atomic.Int32
	status int
	body   string
}

func newFakeWorkOS(t *testing.T) *fakeWorkOS {
	t.Helper()
	f := &fakeWorkOS{status: http.StatusOK}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.URL.Path != "/user_management/authenticate" {
			t.Errorf("WorkOS called at %s", r.URL.Path)
		}
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// succeed makes the fake return a verified user with the given email.
func (f *fakeWorkOS) succeed(workosID, email string, verified bool) {
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"` + workosID + `","sid":"session_` + workosID + `"}`))
	v := "false"
	if verified {
		v = "true"
	}
	f.status = http.StatusOK
	f.body = `{"user":{"id":"` + workosID + `","email":"` + email + `","email_verified":` + v +
		`,"first_name":"Pat","last_name":"Lee"},"access_token":"e30.` + claims + `.sig","refresh_token":"r"}`
}

func (f fixture) handler(wos *fakeWorkOS, staffDomain string) http.Handler {
	return NewHandler(Deps{
		Sessions: f.store,
		Accounts: auth.NewAccounts(f.pool, staffDomain),
		WorkOS:   workos.New("client_123", "sk_test", wos.srv.URL),
		BaseURL:  testBaseURL + "/",
		Logger:   discard,
	})
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// callbackRequest is WorkOS's redirect back, carrying state in the URL and,
// unless cookieState is empty, the state cookie.
func callbackRequest(urlState, cookieState string, extra ...string) *http.Request {
	q := url.Values{"code": {"code_1"}, "state": {urlState}}
	for i := 0; i+1 < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	r := httptest.NewRequest(http.MethodGet, callbackPath+"?"+q.Encode(), nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site") // a top-level redirect from WorkOS
	if cookieState != "" {
		r.AddCookie(&http.Cookie{Name: stateCookie, Value: cookieState})
	}
	return r
}

func TestSignInRedirectsToAuthKitWithState(t *testing.T) {
	wos := newFakeWorkOS(t)
	h := NewHandler(Deps{
		Sessions: session.NewStore(nil), // no database touched
		WorkOS:   workos.New("client_123", "sk_test", wos.srv.URL),
		BaseURL:  testBaseURL,
		Logger:   discard,
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/signin", nil))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := loc.Query()
	if loc.Path != "/user_management/authorize" || q.Get("provider") != "authkit" ||
		q.Get("client_id") != "client_123" || q.Get("redirect_uri") != testBaseURL+"/auth/callback" {
		t.Errorf("Location = %s", loc)
	}
	c := cookieNamed(rec, stateCookie)
	if c == nil || c.Value == "" || c.Value != q.Get("state") || len(c.Value) < 43 {
		t.Fatalf("state cookie %v does not match state %q", c, q.Get("state"))
	}
	checkCookieAttributes(t, c)
	if c.MaxAge <= 0 || c.MaxAge > 3600 {
		t.Errorf("state cookie MaxAge = %d, want short-lived", c.MaxAge)
	}
	if wos.calls.Load() != 0 {
		t.Error("sign-in start called WorkOS")
	}
}

func TestSignInStatesDiffer(t *testing.T) {
	h := noDBHandlerWithWorkOS(t)
	states := map[string]bool{}
	for range 3 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/signin", nil))
		states[cookieNamed(rec, stateCookie).Value] = true
	}
	if len(states) != 3 {
		t.Fatal("sign-in state repeated")
	}
}

func noDBHandlerWithWorkOS(t *testing.T) http.Handler {
	wos := newFakeWorkOS(t)
	return NewHandler(Deps{
		Sessions: session.NewStore(nil),
		Accounts: auth.NewAccounts(nil, "company.example"),
		WorkOS:   workos.New("client_123", "sk_test", wos.srv.URL),
		BaseURL:  testBaseURL,
		Logger:   discard,
	})
}

func TestCallbackRejectsBadStateWithoutCallingWorkOS(t *testing.T) {
	tests := map[string]*http.Request{
		"no cookie":       callbackRequest("abc", ""),
		"mismatch":        callbackRequest("abc", "xyz"),
		"no state in URL": callbackRequest("", "xyz"),
		"provider error":  callbackRequest("abc", "abc", "error", "access_denied"),
	}
	for name, r := range tests {
		t.Run(name, func(t *testing.T) {
			wos := newFakeWorkOS(t)
			h := NewHandler(Deps{
				Sessions: session.NewStore(nil), // proves no database call
				Accounts: auth.NewAccounts(nil, ""),
				WorkOS:   workos.New("client_123", "sk_test", wos.srv.URL),
				BaseURL:  testBaseURL,
				Logger:   discard,
			})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			if wos.calls.Load() != 0 {
				t.Error("WorkOS was called")
			}
			if responseCookie(rec) != nil {
				t.Error("a session cookie was set")
			}
			if !strings.Contains(rec.Body.String(), `href="/signin"`) {
				t.Error("error page has no way to try again")
			}
		})
	}
}

func TestCallbackSignsInAndSignOutEndsBothSessions(t *testing.T) {
	f := newFixture(t)
	wos := newFakeWorkOS(t)
	wos.succeed("user_1", "parent@example.com", true)
	h := f.handler(wos, "company.example")

	// Callback.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, callbackRequest("s1", "s1"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("status %d, Location %q; want 303 to /", rec.Code, rec.Header().Get("Location"))
	}
	if c := cookieNamed(rec, stateCookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("state cookie not cleared: %v", c)
	}
	c := responseCookie(rec)
	if c == nil {
		t.Fatal("no session cookie")
	}
	checkCookieAttributes(t, c)
	if d := time.Until(c.Expires); d < session.Lifetime-time.Minute {
		t.Errorf("customer cookie expires in %v, want 30 days", d)
	}
	sess, err := f.store.Load(context.Background(), c.Value)
	if err != nil {
		t.Fatal(err)
	}
	if sess.Email != "parent@example.com" || sess.WorkOSSessionID != "session_user_1" || sess.IsStaffSession {
		t.Errorf("session = %+v", sess)
	}

	// Home shows the signed-in user and a sign-out form.
	rec = httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(c)
	h.ServeHTTP(rec, r)
	if body := rec.Body.String(); !strings.Contains(body, "parent@example.com") || !strings.Contains(body, `action="/signout"`) {
		t.Errorf("home body = %s", body)
	}

	// Sign-out.
	rec = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodPost, "/signout", nil)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.AddCookie(c)
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("sign-out status = %d, want 303", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if loc.Path != "/user_management/sessions/logout" ||
		loc.Query().Get("session_id") != "session_user_1" || loc.Query().Get("return_to") != testBaseURL+"/" {
		t.Errorf("sign-out Location = %s", loc)
	}
	if cl := responseCookie(rec); cl == nil || cl.MaxAge >= 0 {
		t.Errorf("session cookie not cleared: %v", cl)
	}
	if _, err := f.store.Load(context.Background(), c.Value); err != session.ErrNotFound {
		t.Errorf("session still loads after sign-out: %v", err)
	}
}

func TestCallbackStaffSession(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `insert into users (email, is_staff) values ('ops@company.example', true), ('ops@other.example', true)`)
	wos := newFakeWorkOS(t)
	h := f.handler(wos, "company.example")

	for _, tt := range []struct {
		email string
		staff bool
	}{
		{"ops@company.example", true},
		{"ops@other.example", false},
	} {
		wos.succeed("user_"+tt.email, tt.email, true)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, callbackRequest("s", "s"))
		c := responseCookie(rec)
		if c == nil {
			t.Fatalf("%s: no session cookie (status %d)", tt.email, rec.Code)
		}
		sess, err := f.store.Load(context.Background(), c.Value)
		if err != nil {
			t.Fatal(err)
		}
		if sess.Staff() != tt.staff {
			t.Errorf("%s: Staff() = %v, want %v", tt.email, sess.Staff(), tt.staff)
		}
		if tt.staff {
			if d := time.Until(c.Expires); d > session.StaffLifetime+time.Minute {
				t.Errorf("staff cookie expires in %v, want 12 hours", d)
			}
			// The home page says so.
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.AddCookie(c)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if !strings.Contains(rec.Body.String(), "staff") {
				t.Error("home does not show the staff session")
			}
		}
	}
}

func TestCallbackReplacesAnExistingSession(t *testing.T) {
	f := newFixture(t)
	old := f.signIn(t, "someone@example.com")
	wos := newFakeWorkOS(t)
	wos.succeed("user_2", "parent@example.com", true)

	r := callbackRequest("s", "s")
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: old})
	rec := httptest.NewRecorder()
	f.handler(wos, "").ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if _, err := f.store.Load(context.Background(), old); err != session.ErrNotFound {
		t.Errorf("old session survived a new sign-in: %v", err)
	}
	if c := responseCookie(rec); c == nil || c.Value == old {
		t.Error("new sign-in did not issue a new session ID")
	}
}

func TestCallbackFailuresCreateNoSession(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(*fakeWorkOS)
		status int
	}{
		{"unverified email", func(w *fakeWorkOS) { w.succeed("user_1", "parent@example.com", false) }, http.StatusForbidden},
		{"code rejected", func(w *fakeWorkOS) {
			w.status, w.body = http.StatusBadRequest, `{"error":"invalid_grant","error_description":"expired"}`
		}, http.StatusBadRequest},
		{"WorkOS down", func(w *fakeWorkOS) { w.status, w.body = http.StatusServiceUnavailable, `` }, http.StatusBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			wos := newFakeWorkOS(t)
			tt.setup(wos)
			rec := httptest.NewRecorder()
			f.handler(wos, "").ServeHTTP(rec, callbackRequest("s", "s"))
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if responseCookie(rec) != nil {
				t.Error("session cookie set")
			}
			var n int
			if err := f.pool.QueryRow(context.Background(),
				`select (select count(*) from users) + (select count(*) from sessions)`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Errorf("%d users or sessions written", n)
			}
		})
	}
}

func TestSignOutByHTMXUsesHXRedirect(t *testing.T) {
	f := newFixture(t)
	token := f.signIn(t, "parent@example.com")
	r := httptest.NewRequest(http.MethodPost, "/signout", nil)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("HX-Request", "true")
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	rec := httptest.NewRecorder()
	f.handler(newFakeWorkOS(t), "").ServeHTTP(rec, r)
	if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" {
		t.Fatalf("status %d, Location %q; want 200 and no Location", rec.Code, rec.Header().Get("Location"))
	}
	if !strings.Contains(rec.Header().Get("HX-Redirect"), "/user_management/sessions/logout?") {
		t.Errorf("HX-Redirect = %q", rec.Header().Get("HX-Redirect"))
	}
}

func TestSignOutGuards(t *testing.T) {
	f := newFixture(t)
	token := f.signIn(t, "parent@example.com")
	h := f.handler(newFakeWorkOS(t), "")

	t.Run("signed out already", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/signout", nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
			t.Fatalf("status %d, Location %q", rec.Code, rec.Header().Get("Location"))
		}
	})

	for name, r := range map[string]*http.Request{
		"GET is not allowed": httptest.NewRequest(http.MethodGet, "/signout", nil),
		"cross-site POST":    httptest.NewRequest(http.MethodPost, "/signout", nil),
	} {
		t.Run(name, func(t *testing.T) {
			if r.Method == http.MethodPost {
				r.Header.Set("Sec-Fetch-Site", "cross-site")
				r.Header.Set("Origin", "https://evil.example")
			}
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 405 or 403", rec.Code)
			}
			if _, err := f.store.Load(context.Background(), token); err != nil {
				t.Errorf("session ended: %v", err)
			}
		})
	}
}

func TestHomeSignedOut(t *testing.T) {
	rec := httptest.NewRecorder()
	noDBHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `href="/signin"`) {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("home page may be cached")
	}
}
