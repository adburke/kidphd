package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/adburke/kidphd/internal/db"
	"github.com/adburke/kidphd/internal/dbtest"
	"github.com/adburke/kidphd/internal/workos"
	"github.com/adburke/kidphd/migrations"
)

func TestOnStaffDomain(t *testing.T) {
	a := NewAccounts(nil, " @Company.Example ")
	tests := map[string]bool{
		"ops@company.example":        true,
		"Ops@COMPANY.EXAMPLE":        true,
		"ops@evil.company.example":   false,
		"ops@company.example.evil":   false,
		"company.example@gmail.com":  false,
		"ops@notcompany.example":     false,
		"@company.example":           false,
		"ops@company.example@x.test": false,
	}
	for email, want := range tests {
		if got := a.onStaffDomain(email); got != want {
			t.Errorf("onStaffDomain(%q) = %v, want %v", email, got, want)
		}
	}
	if NewAccounts(nil, "").onStaffDomain("ops@company.example") {
		t.Error("an empty staff domain matched")
	}
}

func TestUnverifiedEmailIsRefusedWithoutDatabase(t *testing.T) {
	// A nil pool proves no query runs.
	_, err := NewAccounts(nil, "company.example").SignIn(context.Background(), workos.Identity{
		UserID: "user_1", Email: "ops@company.example", EmailVerified: false,
	})
	if !errors.Is(err, ErrEmailNotVerified) {
		t.Fatalf("err = %v, want ErrEmailNotVerified", err)
	}
}

// --- Tests against Postgres ---

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := dbtest.EmptyDB(t)
	if _, err := db.Migrate(context.Background(), pool, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func identity(workosID, email string) workos.Identity {
	return workos.Identity{UserID: workosID, Email: email, EmailVerified: true,
		FirstName: "Pat", LastName: "Lee", SessionID: "session_1"}
}

type userRow struct {
	ID, Email, Name string
	ProviderID      *string
}

func users(t *testing.T, pool *pgxpool.Pool) []userRow {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`select id::text, email::text, name, auth_provider_id from users order by created_at, email`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []userRow
	for rows.Next() {
		var u userRow
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.ProviderID); err != nil {
			t.Fatal(err)
		}
		out = append(out, u)
	}
	return out
}

func TestSignInCreatesThenFindsTheSameAccount(t *testing.T) {
	pool := newPool(t)
	a := NewAccounts(pool, "company.example")
	ctx := context.Background()

	first, err := a.SignIn(ctx, identity("user_1", "Parent@Example.com"))
	if err != nil {
		t.Fatal(err)
	}
	// Same person by Google, with different case and a different name.
	id := identity("user_1", "parent@example.COM")
	id.FirstName = "Other"
	second, err := a.SignIn(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if first.UserID != second.UserID {
		t.Fatalf("second sign-in made a new account: %s vs %s", first.UserID, second.UserID)
	}
	if first.StaffSession || second.StaffSession {
		t.Error("a customer got a staff session")
	}
	got := users(t, pool)
	if len(got) != 1 || got[0].Name != "Pat Lee" || got[0].ProviderID == nil || *got[0].ProviderID != "user_1" {
		t.Fatalf("users = %+v", got)
	}
}

func TestSignInClaimsAPreCreatedAccount(t *testing.T) {
	// Staff or an org invite may create the row before the person ever
	// signs in; the first sign-in attaches the WorkOS ID and fills the name.
	pool := newPool(t)
	ctx := context.Background()
	var id string
	if err := pool.QueryRow(ctx, `insert into users (email) values ('teacher@school.example') returning id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	acct, err := NewAccounts(pool, "").SignIn(ctx, identity("user_9", "teacher@school.example"))
	if err != nil {
		t.Fatal(err)
	}
	if acct.UserID != id {
		t.Fatalf("signed into %s, want pre-created %s", acct.UserID, id)
	}
	if got := users(t, pool); got[0].Name != "Pat Lee" || *got[0].ProviderID != "user_9" {
		t.Fatalf("users = %+v", got)
	}
}

func TestSignInWithChangedEmailMovesTheProviderID(t *testing.T) {
	pool := newPool(t)
	a := NewAccounts(pool, "")
	ctx := context.Background()

	old, err := a.SignIn(ctx, identity("user_1", "old@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	moved, err := a.SignIn(ctx, identity("user_1", "new@example.com"))
	if err != nil {
		t.Fatalf("sign-in after email change: %v", err)
	}
	if moved.UserID == old.UserID {
		t.Fatal("a new verified email reached the old account")
	}
	got := users(t, pool)
	if len(got) != 2 || got[0].ProviderID != nil || got[1].ProviderID == nil || *got[1].ProviderID != "user_1" {
		t.Fatalf("users = %+v", got)
	}
}

func TestStaffSessionNeedsFlagAndDomain(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `insert into users (email, is_staff) values
		('ops@company.example', true), ('ops@gmail.example', true)`); err != nil {
		t.Fatal(err)
	}
	a := NewAccounts(pool, "company.example")

	tests := []struct {
		workosID, email string
		want            bool
	}{
		{"user_1", "ops@company.example", true},       // staff, on the MFA domain
		{"user_2", "ops@gmail.example", false},        // staff flag, other domain
		{"user_3", "customer@company.example", false}, // on the domain, not staff
	}
	for _, tt := range tests {
		acct, err := a.SignIn(ctx, identity(tt.workosID, tt.email))
		if err != nil {
			t.Fatal(err)
		}
		if acct.StaffSession != tt.want {
			t.Errorf("%s: StaffSession = %v, want %v", tt.email, acct.StaffSession, tt.want)
		}
	}

	if acct, _ := NewAccounts(pool, "").SignIn(ctx, identity("user_1", "ops@company.example")); acct.StaffSession {
		t.Error("staff session granted with no staff domain configured")
	}
}

func TestSignInDatabaseErrorIsReturned(t *testing.T) {
	pool := newPool(t)
	pool.Close()
	if _, err := NewAccounts(pool, "").SignIn(context.Background(), identity("user_1", "a@example.com")); err == nil {
		t.Fatal("want error from closed pool")
	}
}
