package workos

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// jwt builds an unsigned token with the given claims. Only the payload
// matters to sessionID.
func jwt(claims string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"RS256","kid":"sso_oidc_key_pair_123"}`)) + "." +
		enc([]byte(claims)) + ".c2lnbmF0dXJl"
}

// docsClaims are the claims of the example access token in the WorkOS
// session-token reference.
const docsClaims = `{
  "iss": "https://api.workos.com/user_management/client_123456789",
  "sub": "user_01HBEQKA6K4QJAS93VPE39W1JT",
  "org_id": "org_01HRDMC6CM357W30QMHMQ96Q0S",
  "role": "member",
  "permissions": ["posts:read"],
  "sid": "session_01HQSXZGF8FHF7A9ZZFCW4387R",
  "jti": "01HQSXZXPPFPKMDD32RKTFR6PV",
  "exp": 1709193857,
  "iat": 1709193557
}`

// docsResponse follows the example authenticate response in the WorkOS
// reference.
func docsResponse(accessToken string) string {
	return `{
  "user": {
    "object": "user",
    "id": "user_01E4ZCR3C56J083X43JQXF3JK5",
    "email": "marcelina.davis@example.com",
    "first_name": "Marcelina",
    "last_name": "Davis",
    "email_verified": true,
    "profile_picture_url": "https://workoscdn.com/images/v1/123abc",
    "created_at": "2021-06-25T19:07:33.155Z",
    "updated_at": "2021-06-25T19:07:33.155Z"
  },
  "organization_id": "org_01H945H0YD4F97JN9MATX7BYAG",
  "access_token": "` + accessToken + `",
  "refresh_token": "yAjhKk123NLIjdrBdGZPf8pLIDvK",
  "impersonator": null
}`
}

func TestAuthorizationURL(t *testing.T) {
	c := New("client_123", "sk_test", DefaultBaseURL)
	u, err := url.Parse(c.AuthorizationURL("https://app.example/auth/callback", "st&te"))
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != "https://api.workos.com/user_management/authorize" {
		t.Errorf("endpoint = %q", got)
	}
	want := url.Values{
		"client_id":     {"client_123"},
		"redirect_uri":  {"https://app.example/auth/callback"},
		"response_type": {"code"},
		"provider":      {"authkit"},
		"state":         {"st&te"},
	}
	if got := u.Query(); got.Encode() != want.Encode() {
		t.Errorf("query = %v, want %v", got, want)
	}
	if strings.Contains(u.String(), "sk_test") {
		t.Error("authorization URL contains the API key")
	}
}

func TestLogoutURL(t *testing.T) {
	c := New("client_123", "sk_test", DefaultBaseURL)
	u, err := url.Parse(c.LogoutURL("session_01HQ", "https://app.example/"))
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != "https://api.workos.com/user_management/sessions/logout" {
		t.Errorf("endpoint = %q", got)
	}
	if q := u.Query(); q.Get("session_id") != "session_01HQ" || q.Get("return_to") != "https://app.example/" {
		t.Errorf("query = %v", q)
	}
}

func TestAuthenticateWithCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/user_management/authenticate" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"client_id":     "client_123",
			"client_secret": "sk_test",
			"grant_type":    "authorization_code",
			"code":          "01E2RJ4C05B52KKZ8FSRDAP23J",
		}
		for k, v := range want {
			if body[k] != v {
				t.Errorf("body[%s] = %q, want %q", k, body[k], v)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(docsResponse(jwt(docsClaims))))
	}))
	defer srv.Close()

	id, err := New("client_123", "sk_test", srv.URL).AuthenticateWithCode(context.Background(), "01E2RJ4C05B52KKZ8FSRDAP23J")
	if err != nil {
		t.Fatal(err)
	}
	want := Identity{
		UserID:        "user_01E4ZCR3C56J083X43JQXF3JK5",
		Email:         "marcelina.davis@example.com",
		EmailVerified: true,
		FirstName:     "Marcelina",
		LastName:      "Davis",
		SessionID:     "session_01HQSXZGF8FHF7A9ZZFCW4387R",
	}
	if *id != want {
		t.Errorf("identity = %+v\nwant       %+v", *id, want)
	}
	if id.Name() != "Marcelina Davis" {
		t.Errorf("Name() = %q", id.Name())
	}
}

func TestAuthenticateWithCodeFailures(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		wantCode string // APIError code, or "" for a non-API error
	}{
		{"invalid grant", 400, `{"error":"invalid_grant","error_description":"The code 'x' has expired or is invalid."}`, "invalid_grant"},
		{"code-style error", 403, `{"code":"email_verification_required","message":"Email ownership must be verified before authentication.","pending_authentication_token":"secret"}`, "email_verification_required"},
		{"bad api key", 401, `{"message":"Unauthorized"}`, ""},
		{"server error, not JSON", 502, `<html>bad gateway</html>`, ""},
		{"no user", 200, `{"access_token":"` + jwt(docsClaims) + `"}`, ""},
		{"token without sid", 200, docsResponse(jwt(`{"sub":"user_1"}`)), ""},
		{"token not a JWT", 200, docsResponse("opaque"), ""},
		{"token payload not base64", 200, docsResponse("a.!!!.c"), ""},
		{"body not JSON", 200, `nope`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			id, err := New("client_123", "sk_test", srv.URL).AuthenticateWithCode(context.Background(), "code")
			if err == nil {
				t.Fatalf("got identity %+v, want error", id)
			}
			if strings.Contains(err.Error(), "sk_test") || strings.Contains(err.Error(), "pending_authentication_token") {
				t.Errorf("error leaks a secret: %v", err)
			}
			var apiErr *APIError
			if tt.status >= 300 {
				if !errors.As(err, &apiErr) || apiErr.Status != tt.status {
					t.Fatalf("err = %v, want APIError with status %d", err, tt.status)
				}
				if tt.wantCode != "" && apiErr.Code != tt.wantCode {
					t.Errorf("code = %q, want %q", apiErr.Code, tt.wantCode)
				}
			}
		})
	}
}

func TestAuthenticateWithEmptyCodeMakesNoCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("WorkOS was called")
	}))
	defer srv.Close()
	if _, err := New("c", "k", srv.URL).AuthenticateWithCode(context.Background(), ""); err == nil {
		t.Fatal("want error")
	}
}

func TestAuthenticateRespectsContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New("c", "k", srv.URL).AuthenticateWithCode(ctx, "code"); err == nil {
		t.Fatal("want error from cancelled context")
	}
}
