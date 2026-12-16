package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/adburke/kidphd/internal/auth"
	"github.com/adburke/kidphd/internal/session"
	"github.com/adburke/kidphd/internal/workos"
)

// stateCookie holds the random state for one sign-in attempt, binding the
// WorkOS callback to the browser that started it. Without it, an attacker
// could send a victim to the callback with the attacker's own code and sign
// the victim in as the attacker (login CSRF).
const stateCookie = "__Host-signin-state"

// stateLifetime is how long a sign-in attempt may take on the hosted page.
const stateLifetime = 15 * time.Minute

// callbackPath is the redirect URI registered in the WorkOS dashboard,
// relative to the app's base URL.
const callbackPath = "/auth/callback"

// signIn starts a sign-in: it remembers a random state in a short-lived
// cookie and sends the browser to the AuthKit hosted page. It writes nothing
// to the database.
func (a *app) signIn(w http.ResponseWriter, r *http.Request) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		a.serverError(w, r, "sign-in state", err)
		return
	}
	state := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookie,
		Value:    state,
		Path:     "/",
		MaxAge:   int(stateLifetime / time.Second),
		HttpOnly: true,
		Secure:   true,
		// Lax, so the cookie comes back on WorkOS's top-level redirect to
		// the callback.
		SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, a.workos.AuthorizationURL(a.baseURL+callbackPath, state), http.StatusFound)
}

// callback finishes a sign-in. WorkOS sends the browser here with a one-time
// code; the app exchanges it for the verified identity, finds or creates the
// account and starts a session.
//
// This GET changes state, as every OAuth callback must: WorkOS can only
// redirect here. It is safe because it acts only when the state matches the
// cookie this browser set in signIn, and the code is single-use.
func (a *app) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()

	c, err := r.Cookie(stateCookie)
	clearCookie(w, stateCookie)
	if err != nil || c.Value == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(q.Get("state"))) != 1 {
		a.logger.Warn("sign-in callback with missing or mismatched state")
		a.signInError(w, http.StatusBadRequest, "This sign-in link has expired or was opened in another browser.")
		return
	}
	if e := q.Get("error"); e != "" {
		a.logger.Warn("sign-in returned an error", "error", e, "description", q.Get("error_description"))
		a.signInError(w, http.StatusBadRequest, "Sign-in did not finish.")
		return
	}

	id, err := a.workos.AuthenticateWithCode(r.Context(), q.Get("code"))
	if err != nil {
		var apiErr *workos.APIError
		status := http.StatusBadGateway
		if errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500 {
			status = http.StatusBadRequest
		}
		a.logger.Error("sign-in code exchange failed", "err", err)
		a.signInError(w, status, "We could not finish signing you in.")
		return
	}

	acct, err := a.accounts.SignIn(r.Context(), *id)
	if errors.Is(err, auth.ErrEmailNotVerified) {
		a.logger.Warn("sign-in with unverified email refused", "workos_user", id.UserID)
		a.signInError(w, http.StatusForbidden, "Your email address has not been verified.")
		return
	}
	if err != nil {
		a.serverError(w, r, "sign in", err)
		return
	}

	// Signing in replaces whatever session this browser had, so an old
	// session ID, possibly another person's, never outlives a new sign-in.
	if old, err := r.Cookie(sessionCookie); err == nil {
		if err := a.sessions.Delete(r.Context(), old.Value); err != nil {
			a.serverError(w, r, "replace session", err)
			return
		}
	}
	sess, token, err := a.sessions.Create(r.Context(), acct.UserID, id.SessionID, acct.StaffSession)
	if err != nil {
		a.serverError(w, r, "create session", err)
		return
	}
	setSessionCookie(w, token, sess.ExpiresAt)
	a.logger.Info("signed in", "user_id", acct.UserID, "staff_session", acct.StaffSession)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// signOut ends the session in both places, as the design requires: it
// deletes the app's session row, then sends the browser through the WorkOS
// logout URL so the WorkOS session ends too. Skipping the second step would
// let the user straight back in on the next sign-in.
func (a *app) signOut(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	sess := session.FromContext(r.Context())
	if sess == nil {
		redirect(w, r, "/")
		return
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		// The middleware found a session, so the cookie is there.
		a.serverError(w, r, "sign out", err)
		return
	}
	if err := a.sessions.Delete(r.Context(), c.Value); err != nil {
		a.serverError(w, r, "sign out", err)
		return
	}
	clearSessionCookie(w)
	a.logger.Info("signed out", "user_id", sess.UserID)
	redirect(w, r, a.workos.LogoutURL(sess.WorkOSSessionID, a.baseURL+"/"))
}

// redirect sends the browser to url after a POST: with HX-Redirect for an
// htmx request, which htmx follows with a full page load, and with 303
// otherwise. An htmx request would follow a 303 inside the XHR instead, which
// fails for a cross-origin target such as the WorkOS logout URL.
func redirect(w http.ResponseWriter, r *http.Request, url string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", url)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, url, http.StatusSeeOther)
}

// clearCookie tells the browser to drop a __Host- cookie.
func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}
