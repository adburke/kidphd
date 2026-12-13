// Package web builds the app's HTTP handler.
//
// Every request passes through, in order: security headers (HSTS), Go's
// cross-origin protection, and the session middleware. Cross-origin
// protection runs before the session lookup, so a rejected request costs no
// database call.
package web

import (
	"log/slog"
	"net/http"

	"github.com/adburke/kidphd/internal/session"
)

// NewHandler returns the app's root handler.
func NewHandler(sessions *session.Store, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)

	return securityHeaders(crossOriginProtection(logger).Handler(
		withSession(sessions, logger, mux)))
}

// healthz is Railway's deploy health check. It reports that the process is
// serving; it does not check dependencies, so a database blip does not make
// Railway roll back a deploy.
func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok\n"))
}
