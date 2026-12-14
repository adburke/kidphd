package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/adburke/kidphd/internal/session"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// noDBHandler builds the real handler with a session store that has no
// database. It panics if a request reaches the store, which is how these
// tests prove a request never got that far.
func noDBHandler() http.Handler {
	return NewHandler(Deps{Sessions: session.NewStore(nil), Logger: discard})
}

// wellFormedToken has the shape of a real session token, so the store would
// go to the database with it.
var wellFormedToken = strings.Repeat("A", 43)

func TestHealthz(t *testing.T) {
	h := noDBHandler()

	tests := []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/healthz", http.StatusOK},
		{http.MethodHead, "/healthz", http.StatusOK},
		{http.MethodPost, "/healthz", http.StatusMethodNotAllowed},
		{http.MethodGet, "/nope", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if got := rec.Body.String(); got != "ok\n" {
		t.Errorf("body = %q, want %q", got, "ok\n")
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	h := noDBHandler()
	cases := map[string]*http.Request{
		"ok":                  httptest.NewRequest(http.MethodGet, "/healthz", nil),
		"not found":           httptest.NewRequest(http.MethodGet, "/nope", nil),
		"cross-origin reject": crossSitePost("/healthz"),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			want := map[string]string{
				"Strict-Transport-Security": "max-age=31536000",
				"X-Content-Type-Options":    "nosniff",
				"Content-Security-Policy":   "frame-ancestors 'none'",
			}
			for k, v := range want {
				if got := rec.Header().Get(k); got != v {
					t.Errorf("%s = %q, want %q", k, got, v)
				}
			}
		})
	}
}

func crossSitePost(path string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "https://app.example"+path, strings.NewReader("a=1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Origin", "https://evil.example")
	return r
}

func TestCrossOriginProtection(t *testing.T) {
	h := noDBHandler()

	tests := []struct {
		name    string
		method  string
		headers map[string]string
		want    int
	}{
		// Rejected before routing, so the status is 403, not 405.
		{"cross-site form post", http.MethodPost,
			map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, http.StatusForbidden},
		{"cross-site htmx post", http.MethodPost,
			map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example", "HX-Request": "true"}, http.StatusForbidden},
		{"same-site but other subdomain", http.MethodPost,
			map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://other.app.example"}, http.StatusForbidden},
		{"cross-site delete", http.MethodDelete,
			map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"older browser, foreign Origin only", http.MethodPost,
			map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"opaque origin from a file or sandbox", http.MethodPost,
			map[string]string{"Origin": "null"}, http.StatusForbidden},

		// Allowed through to the router, which answers 405 for POST /healthz.
		{"same-origin post", http.MethodPost,
			map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "https://app.example"}, http.StatusMethodNotAllowed},
		{"typed into the address bar", http.MethodPost,
			map[string]string{"Sec-Fetch-Site": "none"}, http.StatusMethodNotAllowed},
		{"older browser, same Origin", http.MethodPost,
			map[string]string{"Origin": "https://app.example"}, http.StatusMethodNotAllowed},
		{"non-browser client such as a webhook", http.MethodPost, nil, http.StatusMethodNotAllowed},

		// Safe methods always pass, which is why they must never change state.
		{"cross-site get", http.MethodGet,
			map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(tt.method, "https://app.example/healthz", nil)
			for k, v := range tt.headers {
				r.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestCrossOriginRejectedBeforeSessionLookup(t *testing.T) {
	// The store has no database, so reaching it would panic.
	r := crossSitePost("/healthz")
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: wellFormedToken})
	rec := httptest.NewRecorder()
	noDBHandler().ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}
