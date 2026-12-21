//go:build integration

package auth_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PazVz/mini_coder/internal/auth"
	"github.com/PazVz/mini_coder/internal/database/dbgen"
)

type blockedResetSender chan struct{}

func (s blockedResetSender) Send(ctx context.Context, _, _, _ string) error {
	select {
	case <-s:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestPasswordResetLimitsPendingDeliveries(t *testing.T) {
	accounts, pool := newService(t)
	user := setup(t, accounts)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, "UPDATE users SET email_verified_at=now()"); err != nil {
		t.Fatal(err)
	}
	sender := make(blockedResetSender)
	service, err := auth.NewEmailService(accounts, auth.EmailConfig{
		Sender:    sender,
		PublicURL: "https://mini.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() { close(sender) })
	defer service.WaitForDeliveries()
	defer release()

	// Each request must return while SMTP is still blocked. Only the fifth
	// attempt should be rejected, before it can consume the last mailbox quota.
	for range 4 {
		if err := service.RequestPasswordReset(ctx, user.Email); err != nil {
			t.Fatal(err)
		}
		allowEmailResend(t, pool)
	}
	var limit *auth.EmailRateLimitError
	if err := service.RequestPasswordReset(ctx, user.Email); !errors.As(err, &limit) || limit.RetryAfter != 1 {
		t.Fatalf("request while all deliveries are busy = %v, want retry after 1 second", err)
	}
	release()
	service.WaitForDeliveries()
	if err := service.RequestPasswordReset(ctx, user.Email); err != nil {
		t.Fatalf("request after draining deliveries: %v", err)
	}
}

func TestPasswordResetEligibilityAndQuota(t *testing.T) {
	_, service, pool, sender := newEmailWorkflow(t)
	ctx := t.Context()
	for _, tc := range []struct{ name, email, update string }{
		{"unknown", "absent@example.com", ""},
		{"unverified", "admin@example.com", ""},
		{"disabled", "admin@example.com", "UPDATE users SET email_verified_at=now(), status='disabled'"},
		{"passwordless", "admin@example.com", "UPDATE users SET status='active', email_verified_at=now(), password_hash=NULL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.update != "" {
				if _, err := pool.Exec(ctx, tc.update); err != nil {
					t.Fatal(err)
				}
			}
			allowEmailResend(t, pool)
			if err := service.RequestPasswordReset(ctx, tc.email); err != nil {
				t.Fatalf("request disclosed ineligible account: %v", err)
			}
			service.WaitForDeliveries()
			if len(sender.messages) != 0 {
				t.Fatal("sent recovery mail to ineligible account")
			}
			var count int
			if err := pool.QueryRow(ctx, "SELECT count(*) FROM email_actions").Scan(&count); err != nil || count != 0 {
				t.Fatalf("stored proofs = %d, err = %v", count, err)
			}
			if err := service.RequestPasswordReset(ctx, tc.email); !errors.Is(err, auth.ErrEmailRateLimited) {
				t.Fatalf("repeat request bypassed mailbox quota: %v", err)
			}
		})
	}
}

func TestPasswordResetLifecycle(t *testing.T) {
	accounts, _, pool, sender := newEmailWorkflow(t)
	ctx := t.Context()
	// Recovery is available to existing accounts even when public signup is closed.
	service, err := auth.NewEmailService(accounts, auth.EmailConfig{
		Sender:    sender,
		PublicURL: "https://mini.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	first := login(t, accounts)
	second := login(t, accounts)
	if err := service.RequestEmailVerification(ctx, first.User.ID, first.Token); err != nil {
		t.Fatal(err)
	}
	proof := emailToken(t, sender.last(t))
	reset := auth.PasswordReset{
		Token:       proof,
		NewPassword: "another strong password",
	}
	if err := service.ResetPassword(ctx, reset); !errors.Is(err, auth.ErrInvalidEmailToken) {
		t.Fatalf("accepted verification proof for reset: %v", err)
	}
	if _, err := service.ConfirmEmail(ctx, first.User.ID, first.Token, proof); err != nil {
		t.Fatal(err)
	}
	request := func() string {
		t.Helper()
		allowEmailResend(t, pool)
		if err := service.RequestPasswordReset(ctx, "ADMIN@example.com"); err != nil {
			t.Fatal(err)
		}
		service.WaitForDeliveries()
		mail := sender.last(t)
		if mail.to != first.User.Email || mail.subject != "重置 mini_coder 密码" {
			t.Fatalf("unexpected reset mail to=%q subject=%q", mail.to, mail.subject)
		}
		return emailToken(t, mail)
	}
	reset.Token = request()
	newToken := request()
	if err := service.ResetPassword(ctx, reset); !errors.Is(err, auth.ErrInvalidEmailToken) {
		t.Fatalf("replaced proof accepted: %v", err)
	}
	if _, err := service.ConfirmEmail(ctx, first.User.ID, first.Token, newToken); !errors.Is(err, auth.ErrInvalidEmailToken) {
		t.Fatalf("reset proof accepted for email confirmation: %v", err)
	}
	weak := auth.PasswordReset{
		Token:       newToken,
		NewPassword: "short",
	}
	var validation *auth.ValidationError
	if err := service.ResetPassword(ctx, weak); !errors.As(err, &validation) {
		t.Fatalf("weak new password = %v, want validation error", err)
	}
	reset.Token = newToken
	// A failed credential update must roll back consumption and session revocation.
	if _, err := pool.Exec(ctx, `CREATE FUNCTION reject_reset() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'test password update failure'; END; $$;
		CREATE TRIGGER reject_reset BEFORE UPDATE OF password_hash ON users FOR EACH ROW EXECUTE FUNCTION reject_reset()`); err != nil {
		t.Fatal(err)
	}
	if err := service.ResetPassword(ctx, reset); err == nil {
		t.Fatal("ignored password update failure")
	}
	if _, err := accounts.Authenticate(ctx, first.Token); err != nil {
		t.Fatalf("failed reset revoked session: %v", err)
	}
	if _, err := pool.Exec(ctx, "DROP TRIGGER reject_reset ON users"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() { results <- service.ResetPassword(ctx, reset) })
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, auth.ErrInvalidEmailToken) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent reset successes = %d", successes)
	}
	for _, token := range []string{first.Token, second.Token} {
		if _, err := accounts.Authenticate(ctx, token); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("old session survived reset: %v", err)
		}
	}
	if _, err := accounts.Login(ctx, credentials); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("old password login: %v", err)
	}
	if _, err := accounts.Login(ctx, auth.Credentials{
		Username: credentials.Username,
		Password: reset.NewPassword,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPasswordResetRechecksExpiryAfterWaitingForProof(t *testing.T) {
	_, service, pool, sender := newEmailWorkflow(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, "UPDATE users SET email_verified_at=now()"); err != nil {
		t.Fatal(err)
	}
	if err := service.RequestPasswordReset(ctx, "admin@example.com"); err != nil {
		t.Fatal(err)
	}
	service.WaitForDeliveries()
	input := auth.PasswordReset{
		Token:       emailToken(t, sender.last(t)),
		NewPassword: "another strong password",
	}
	assertProofExpiresWhileLocked(t, pool, func() error {
		return service.ResetPassword(ctx, input)
	})
}

func TestPasswordResetInvalidation(t *testing.T) {
	for _, tc := range []struct{ name, update string }{
		{"expired", "UPDATE email_actions SET created_at=now()-interval '2 hours', expires_at=now()-interval '1 hour'"},
		{"email_changed", "UPDATE users SET email='changed@example.com'"},
		{"disabled_then_enabled", "UPDATE users SET status='disabled'; UPDATE users SET status='active'"},
		{"password_changed", "UPDATE users SET password_hash='changed password hash'"},
		{"delivery_failed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accounts, service, pool, sender := newEmailWorkflow(t)
			ctx := t.Context()
			user := login(t, accounts).User
			if err := dbgen.New(pool).SetVerifiedEmail(ctx, dbgen.SetVerifiedEmailParams{
				ID:    user.ID,
				Email: pgtype.Text{String: user.Email, Valid: true},
			}); err != nil {
				t.Fatal(err)
			}
			if tc.name == "delivery_failed" {
				sender.err = errors.New("SMTP unavailable")
			}
			if err := service.RequestPasswordReset(ctx, user.Email); err != nil {
				t.Fatal(err)
			}
			service.WaitForDeliveries()
			if tc.update != "" {
				if _, err := pool.Exec(ctx, tc.update); err != nil {
					t.Fatal(err)
				}
			}
			input := auth.PasswordReset{
				Token:       emailToken(t, sender.last(t)),
				NewPassword: "another strong password",
			}
			if err := service.ResetPassword(ctx, input); !errors.Is(err, auth.ErrInvalidEmailToken) {
				t.Fatalf("invalidated proof accepted: %v", err)
			}
		})
	}
}
