//go:build integration

package database_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PazVz/mini_coder/internal/database/dbgen"
	"github.com/PazVz/mini_coder/internal/testutil"
)

func TestEmailVerificationMigrationRoundTrip(t *testing.T) {
	pool, provider := testutil.NewDatabase(t)
	ctx := t.Context()
	if _, err := provider.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	queries := dbgen.New(pool)
	before, err := queries.CreateUser(ctx, dbgen.CreateUserParams{
		Username: "existing",
		Email:    pgtype.Text{String: "existing@example.com", Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	migrateUp(t, provider)
	if after, err := queries.GetUserByID(ctx, before.ID); err != nil || after != dbgen.User(before) {
		t.Fatalf("verification upgrade changed existing account: %+v error=%v", after, err)
	}
	if err := queries.CreateEmailAction(ctx, dbgen.CreateEmailActionParams{
		TokenHash: make([]byte, 32),
		Purpose:   "verify_email",
		UserID:    pgtype.Int8{Int64: before.ID, Valid: true},
		Email:     before.Email.String,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if after, err := queries.GetUserByID(ctx, before.ID); err != nil || after != dbgen.User(before) {
		t.Fatalf("verification downgrade changed existing account: %+v error=%v", after, err)
	}
	migrateUp(t, provider)
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM email_actions").Scan(&count); err != nil || count != 0 {
		t.Fatalf("verification downgrade restored a stale proof: %d error=%v", count, err)
	}
}

func TestPasswordResetMigrationPreservesMaintenanceProof(t *testing.T) {
	pool, provider := testutil.NewDatabase(t)
	ctx := t.Context()
	if _, err := provider.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	queries := dbgen.New(pool)
	user, err := queries.CreateUser(ctx, dbgen.CreateUserParams{Username: "existing"})
	if err != nil {
		t.Fatal(err)
	}
	action := dbgen.CreateEmailActionParams{
		TokenHash: make([]byte, 32),
		Purpose:   "change_email",
		UserID:    pgtype.Int8{Int64: user.ID, Valid: true},
		Email:     "new@example.com",
	}
	if err := queries.CreateEmailAction(ctx, action); err != nil {
		t.Fatal(err)
	}
	migrateUp(t, provider)
	action.Purpose = "reset_password"
	action.TokenHash[0] = 1
	if err := queries.CreateEmailAction(ctx, action); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	migrateUp(t, provider)
	var purpose string
	if err := pool.QueryRow(ctx, "SELECT string_agg(purpose, ',') FROM email_actions").Scan(&purpose); err != nil || purpose != "change_email" {
		t.Fatalf("proofs after reset migration round trip = %q, error = %v", purpose, err)
	}
}
