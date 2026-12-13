package web

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/adburke/kidphd/internal/session"
)

// sessionCookie is the cookie holding the session ID. The __Host- prefix
// makes browsers refuse it unless it is Secure, has Path=/ and no Domain, so
// no other host or subdomain can set or shadow it.
const sessionCookie = "__Host-session"

// withSession puts the signed-in user's session on the request context, read
// with session.FromContext. A request with no cookie, or with one naming no
// live session, continues signed out; a stale cookie is cleared. Each request
// reads Postgres alone: nothing about the session is cached in memory.
func withSession(store *session.Store, logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}

		sess, err := store.Load(r.Context(), c.Value)
		switch {
		case errors.Is(err, session.ErrNotFound):
			clearSessionCookie(w)
			next.ServeHTTP(w, r)
			return
		case err != nil:
			// Fail closed: never treat the request as signed out or signed
			// in when the session could not be read.
			logger.Error("load session", "err", err, "path", r.URL.Path)
			http.Error(w, "Something went wrong. Please try again.", http.StatusInternalServerError)
			return
		}

		if sess.Refreshed {
			setSessionCookie(w, c.Value, sess.ExpiresAt)
		}
		next.ServeHTTP(w, r.WithContext(session.NewContext(r.Context(), sess)))
	})
}

// setSessionCookie sends the session cookie, expiring with the session.
func setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires.UTC(),
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearSessionCookie tells the browser to drop the session cookie.
func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}
