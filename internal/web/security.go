package web

import (
	"log/slog"
	"net/http"
)

// hstsValue tells browsers to use HTTPS only for this host for a year.
// includeSubDomains and preload are left off until production's custom
// domain is chosen in task R-02, since they would bind every subdomain.
const hstsValue = "max-age=31536000"

// securityHeaders sets headers every response carries. Railway terminates
// TLS, so the app sees plain HTTP; browsers ignore HSTS received over HTTP,
// which makes it safe to send unconditionally, including in local
// development.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Strict-Transport-Security", hstsValue)
		h.Set("X-Content-Type-Options", "nosniff")
		// No page may frame ours, so a cross-site page cannot trick a
		// click on a same-origin form.
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// crossOriginProtection rejects cross-origin browser requests that use
// unsafe methods (POST, PUT, PATCH, DELETE), which is the app's CSRF defense
// together with SameSite=Lax cookies. GET, HEAD and OPTIONS always pass, so
// they must never change state.
//
// Webhooks from Stripe, Mux and Mailgun carry no browser headers and pass;
// they are protected by their signatures instead. No origin is trusted and
// no path bypasses the check.
func crossOriginProtection(logger *slog.Logger) *http.CrossOriginProtection {
	c := http.NewCrossOriginProtection()
	c.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logger.Warn("cross-origin request rejected",
			"method", r.Method,
			"path", r.URL.Path,
			"sec_fetch_site", r.Header.Get("Sec-Fetch-Site"),
			"origin", r.Header.Get("Origin"),
		)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("Forbidden: cross-origin request\n"))
	}))
	return c
}
