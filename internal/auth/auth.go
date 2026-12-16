// Package auth turns a WorkOS sign-in into an account in our users table.
//
// An account is identified by its verified email (docs/design.md, "Sign-in"):
// signing in by email code, Google or Microsoft with the same verified email
// reaches the same users row.
package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/adburke/kidphd/internal/workos"
)

// ErrEmailNotVerified means WorkOS returned an email it has not verified,
// which must never identify an account.
var ErrEmailNotVerified = errors.New("auth: email not verified")

// Account is the signed-in user, as the new session needs it.
type Account struct {
	UserID string
	// StaffSession is true when the user is flagged as staff and signed in
	// with an address on the staff email domain. WorkOS requires MFA for that
	// domain, so a staff session always went through MFA. A staff-flagged
	// user signing in with any other address gets an ordinary session.
	StaffSession bool
}

// Accounts finds and creates accounts.
type Accounts struct {
	pool        *pgxpool.Pool
	staffDomain string // lower case, without "@"
}

// NewAccounts returns Accounts backed by pool. staffDomain is the email
// domain WorkOS requires MFA for, such as "example.com". An empty domain
// means no session is ever a staff session.
func NewAccounts(pool *pgxpool.Pool, staffDomain string) *Accounts {
	return &Accounts{
		pool:        pool,
		staffDomain: strings.ToLower(strings.TrimPrefix(strings.TrimSpace(staffDomain), "@")),
	}
}

// SignIn finds the users row for id's verified email, or creates it, and
// records the WorkOS user ID on it. An existing name is kept; an empty one is
// filled from WorkOS.
func (a *Accounts) SignIn(ctx context.Context, id workos.Identity) (Account, error) {
	if !id.EmailVerified {
		return Account{}, ErrEmailNotVerified
	}
	email := strings.TrimSpace(id.Email)
	if email == "" || id.UserID == "" {
		return Account{}, errors.New("auth: identity has no email or user ID")
	}

	var acct Account
	var isStaff bool
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		// The email identifies the account. If WorkOS now reports this
		// WorkOS user under a different email (the person changed it), the
		// old row lets go of the WorkOS ID so the unique constraint holds.
		if _, err := tx.Exec(ctx, `
			update users set auth_provider_id = null, updated_at = now()
			where auth_provider_id = $1 and email <> $2::citext`,
			id.UserID, email); err != nil {
			return fmt.Errorf("release provider id: %w", err)
		}
		return tx.QueryRow(ctx, `
			insert into users (email, name, auth_provider_id)
			values ($1, $2, $3)
			on conflict (email) do update
			  set auth_provider_id = excluded.auth_provider_id,
			      name = case when users.name = '' then excluded.name else users.name end,
			      updated_at = now()
			returning id::text, is_staff`,
			email, id.Name(), id.UserID,
		).Scan(&acct.UserID, &isStaff)
	})
	if err != nil {
		return Account{}, fmt.Errorf("auth: sign in: %w", err)
	}

	// Task 1-16 activates any pending invite for this email here.

	acct.StaffSession = isStaff && a.onStaffDomain(email)
	return acct, nil
}

// onStaffDomain reports whether email's domain is exactly the staff domain.
// A subdomain does not count.
func (a *Accounts) onStaffDomain(email string) bool {
	if a.staffDomain == "" {
		return false
	}
	at := strings.LastIndexByte(email, '@')
	return at > 0 && strings.ToLower(email[at+1:]) == a.staffDomain
}
