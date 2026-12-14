// Package web builds the app's HTTP handler.
//
// Every request passes through, in order: security headers (HSTS), Go's
// cross-origin protection, and the session middleware. Cross-origin
// protection runs before the session lookup, so a rejected request costs no
// database call.
package web

import (
	"embed"
	"html/template"
	"log/slog"
	"net/http"
	"strings"

	"github.com/adburke/kidphd/internal/auth"
	"github.com/adburke/kidphd/internal/session"
	"github.com/adburke/kidphd/internal/workos"
)

//go:embed templates/*.gohtml
var templateFS embed.FS

var templates = template.Must(template.ParseFS(templateFS, "templates/*.gohtml"))

// Deps is what the handler needs.
type Deps struct {
	Sessions *session.Store
	Accounts *auth.Accounts
	WorkOS   *workos.Client
	// BaseURL is the app's public origin, such as
	// https://app-staging.up.railway.app. The WorkOS redirect URI and the
	// return address after sign-out are built from it.
	BaseURL string
	Logger  *slog.Logger
}

type app struct {
	sessions *session.Store
	accounts *auth.Accounts
	workos   *workos.Client
	baseURL  string
	logger   *slog.Logger
}

// NewHandler returns the app's root handler.
func NewHandler(d Deps) http.Handler {
	a := &app{
		sessions: d.Sessions,
		accounts: d.Accounts,
		workos:   d.WorkOS,
		baseURL:  strings.TrimRight(d.BaseURL, "/"),
		logger:   d.Logger,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /{$}", a.home)
	mux.HandleFunc("GET /signin", a.signIn)
	mux.HandleFunc("GET "+callbackPath, a.callback)
	mux.HandleFunc("POST /signout", a.signOut)

	return securityHeaders(crossOriginProtection(d.Logger).Handler(
		withSession(d.Sessions, d.Logger, mux)))
}

// healthz is Railway's deploy health check. It reports that the process is
// serving; it does not check dependencies, so a database blip does not make
// Railway roll back a deploy.
func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok\n"))
}

// home is a placeholder front page showing who is signed in. The catalog
// replaces it in task 1-08.
func (a *app) home(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a.render(w, http.StatusOK, "home", session.FromContext(r.Context()))
}

// signInError shows why a sign-in failed, with a way to try again.
func (a *app) signInError(w http.ResponseWriter, status int, message string) {
	a.render(w, status, "signin_error", message)
}

// serverError logs err and answers 500 without detail.
func (a *app) serverError(w http.ResponseWriter, r *http.Request, what string, err error) {
	a.logger.Error(what, "err", err, "path", r.URL.Path)
	http.Error(w, "Something went wrong. Please try again.", http.StatusInternalServerError)
}

// render writes a named template. Templates are parsed at startup, so the
// only failure here is a broken connection.
func (a *app) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := templates.ExecuteTemplate(w, name, data); err != nil {
		a.logger.Error("render", "template", name, "err", err)
	}
}
