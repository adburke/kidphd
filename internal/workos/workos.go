// Package workos calls the WorkOS User Management API over HTTPS for AuthKit
// sign-in and sign-out. WorkOS is used for sign-in only: after the callback
// the app keeps its own sessions (see docs/design.md, "Auth and organization
// onboarding").
//
// API reference: https://workos.com/docs/reference/user-management
package workos

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is the WorkOS API.
const DefaultBaseURL = "https://api.workos.com"

// maxResponseBytes caps how much of a WorkOS response is read.
const maxResponseBytes = 1 << 20

// Client calls WorkOS. Create it with New.
type Client struct {
	clientID string
	apiKey   string
	baseURL  string
	http     *http.Client
}

// New returns a Client for the given WorkOS client ID and API key, with a
// timeout on every call. baseURL is normally DefaultBaseURL; tests point it
// at a fake server.
func New(clientID, apiKey, baseURL string) *Client {
	return &Client{
		clientID: clientID,
		apiKey:   apiKey,
		baseURL:  strings.TrimRight(baseURL, "/"),
		http:     &http.Client{Timeout: 10 * time.Second},
	}
}

// AuthorizationURL is where the browser goes to sign in on the AuthKit
// hosted page. WorkOS sends the browser back to redirectURI with a one-time
// code and the same state.
func (c *Client) AuthorizationURL(redirectURI, state string) string {
	q := url.Values{
		"client_id":     {c.clientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"provider":      {"authkit"},
		"state":         {state},
	}
	return c.baseURL + "/user_management/authorize?" + q.Encode()
}

// LogoutURL is where the browser goes to end its WorkOS session after the
// app has deleted its own. WorkOS then sends it to returnTo.
func (c *Client) LogoutURL(sessionID, returnTo string) string {
	q := url.Values{
		"session_id": {sessionID},
		"return_to":  {returnTo},
	}
	return c.baseURL + "/user_management/sessions/logout?" + q.Encode()
}

// Identity is the signed-in person WorkOS returns for a code.
type Identity struct {
	UserID        string // WorkOS user ID, stored as users.auth_provider_id
	Email         string
	EmailVerified bool
	FirstName     string
	LastName      string
	SessionID     string // WorkOS session ID, needed for sign-out
}

// Name joins the first and last name.
func (id Identity) Name() string {
	return strings.TrimSpace(id.FirstName + " " + id.LastName)
}

// APIError is a non-2xx answer from WorkOS. Its fields come from the WorkOS
// error body and never include secrets.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("workos: status %d: %s: %s", e.Status, e.Code, e.Message)
}

// AuthenticateWithCode exchanges the one-time code from the callback for the
// user's identity, with one HTTPS call.
func (c *Client) AuthenticateWithCode(ctx context.Context, code string) (*Identity, error) {
	if code == "" {
		return nil, errors.New("workos: empty code")
	}
	body, err := json.Marshal(map[string]string{
		"client_id":     c.clientID,
		"client_secret": c.apiKey,
		"grant_type":    "authorization_code",
		"code":          code,
	})
	if err != nil {
		return nil, fmt.Errorf("workos: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/user_management/authenticate", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("workos: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("workos: authenticate: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("workos: read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, apiError(resp.StatusCode, raw)
	}

	var out struct {
		User struct {
			ID            string `json:"id"`
			Email         string `json:"email"`
			EmailVerified bool   `json:"email_verified"`
			FirstName     string `json:"first_name"`
			LastName      string `json:"last_name"`
		} `json:"user"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("workos: decode response: %w", err)
	}
	if out.User.ID == "" || out.User.Email == "" {
		return nil, errors.New("workos: response has no user")
	}
	sid, err := sessionID(out.AccessToken)
	if err != nil {
		return nil, err
	}
	return &Identity{
		UserID:        out.User.ID,
		Email:         out.User.Email,
		EmailVerified: out.User.EmailVerified,
		FirstName:     out.User.FirstName,
		LastName:      out.User.LastName,
		SessionID:     sid,
	}, nil
}

// apiError builds an APIError from a WorkOS error body, which uses either
// {"code","message"} or the OAuth {"error","error_description"} shape.
func apiError(status int, raw []byte) *APIError {
	var body struct {
		Code             string `json:"code"`
		Message          string `json:"message"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.Unmarshal(raw, &body)
	e := &APIError{Status: status, Code: body.Code, Message: body.Message}
	if e.Code == "" {
		e.Code = body.Error
	}
	if e.Message == "" {
		e.Message = body.ErrorDescription
	}
	return e
}

// sessionID reads the sid claim from a WorkOS access token.
//
// The signature is not checked. The token arrives in the response to our own
// authenticated HTTPS call to api.workos.com, so TLS already proves where it
// came from (the same reasoning as OpenID Connect Core 3.1.3.7 for an ID
// token from the token endpoint). The app uses the claim only to build the
// logout URL, and never accepts the token from a browser.
func sessionID(accessToken string) (string, error) {
	parts := strings.Split(accessToken, ".")
	if len(parts) != 3 {
		return "", errors.New("workos: access token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("workos: access token payload: %w", err)
	}
	var claims struct {
		SID string `json:"sid"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", fmt.Errorf("workos: access token claims: %w", err)
	}
	if claims.SID == "" {
		return "", errors.New("workos: access token has no sid claim")
	}
	return claims.SID, nil
}
