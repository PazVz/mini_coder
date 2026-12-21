package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PazVz/mini_coder/internal/database/dbgen"
)

// PasswordReset replaces a forgotten local password using a mailbox proof.
type PasswordReset struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

// RequestPasswordReset accepts the same request for every valid mailbox. SMTP runs
// outside the request so the response does not wait for delivery.
func (s *EmailService) RequestPasswordReset(ctx context.Context, value string) error {
	if s.sender == nil {
		return ErrEmailUnavailable
	}
	email, err := validatedEmail(value)
	if err != nil {
		return err
	}
	select {
	case s.resetSlots <- struct{}{}:
	default:
		return &EmailRateLimitError{RetryAfter: 1}
	}
	recipient, token, err := s.preparePasswordReset(ctx, email)
	if err != nil || token == "" {
		<-s.resetSlots
		return err
	}
	s.resetDeliveries.Go(func() {
		defer func() { <-s.resetSlots }()
		deliveryCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.sendProof(deliveryCtx, token, recipient, "reset_password"); err != nil && !errors.Is(err, ErrEmailDelivery) {
			// sendProof already logs transport failures; proof cleanup errors need separate attention.
			s.logger.Error("password reset proof cleanup failed", "error", err)
		}
	})
	return nil
}

// WaitForDeliveries drains accepted reset mail after the HTTP server stops.
func (s *EmailService) WaitForDeliveries() {
	s.resetDeliveries.Wait()
}

func (s *EmailService) preparePasswordReset(ctx context.Context, email string) (string, string, error) {
	tx, err := s.auth.pool.Begin(ctx)
	if err != nil {
		return "", "", fmt.Errorf("begin password reset request: %w", err)
	}
	defer tx.Rollback(context.Background())
	queries := s.auth.queries.WithTx(tx)
	// Account changes lock the user before the shared mailbox quota.
	user, err := queries.LockPasswordResetRecipient(ctx, email)
	eligible := err == nil
	if !eligible && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", fmt.Errorf("lock password reset recipient: %w", err)
	}
	if err := reserveEmail(ctx, queries, email); err != nil {
		return "", "", err
	}
	var token string
	if eligible {
		id := pgtype.Int8{Int64: user.ID, Valid: true}
		if err := queries.DeletePasswordResetAction(ctx, id); err != nil {
			return "", "", fmt.Errorf("replace password reset proof: %w", err)
		}
		token, err = createEmailAction(ctx, queries, "reset_password", id, user.Email.String)
		if err != nil {
			return "", "", err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", fmt.Errorf("commit password reset request: %w", err)
	}
	return user.Email.String, token, nil
}

// ResetPassword consumes the proof and revokes all sessions via the password update trigger.
func (s *EmailService) ResetPassword(ctx context.Context, input PasswordReset) error {
	if s.sender == nil {
		return ErrEmailUnavailable
	}
	if !validToken(input.Token) {
		return ErrInvalidEmailToken
	}
	if !validPassword(input.NewPassword) {
		return &ValidationError{Fields: []FieldError{{
			Field:  "new_password",
			Code:   "invalid_length",
			Detail: "新密码至少 12 个字符，最多 1024 字节",
		}}}
	}
	tx, err := s.auth.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin password reset: %w", err)
	}
	defer tx.Rollback(context.Background())
	queries := s.auth.queries.WithTx(tx)
	hash := tokenHash(input.Token)
	id, err := queries.LockPasswordResetUserAndAction(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidEmailToken
	}
	if err != nil {
		return fmt.Errorf("lock password reset user and proof: %w", err)
	}
	// DELETE can evaluate expiry before waiting for a lock. Check it only after
	// locking both the account and the proof in the preceding statement.
	_, err = queries.ConsumePasswordResetAction(ctx, dbgen.ConsumePasswordResetActionParams{
		TokenHash: hash,
		UserID:    pgtype.Int8{Int64: id, Valid: true},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidEmailToken
	}
	if err != nil {
		return fmt.Errorf("consume password reset proof: %w", err)
	}
	// Triggers in migrations 00004 and 00005 revoke sessions and pending proofs.
	if err := queries.UpdatePassword(ctx, dbgen.UpdatePasswordParams{
		ID:           id,
		PasswordHash: pgtype.Text{String: hashPassword(input.NewPassword), Valid: true},
	}); err != nil {
		return fmt.Errorf("update recovered password: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit password reset: %w", err)
	}
	return nil
}
