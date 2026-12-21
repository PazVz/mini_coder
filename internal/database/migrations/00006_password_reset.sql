-- +goose Up
ALTER TABLE email_actions DROP CONSTRAINT email_actions_purpose_check;
ALTER TABLE email_actions ADD CONSTRAINT email_actions_purpose_check
    CHECK (purpose IN ('register', 'verify_email', 'change_email', 'reset_password'));

DROP INDEX email_actions_user_key;
CREATE UNIQUE INDEX email_actions_user_key ON email_actions (user_id)
    WHERE purpose IN ('verify_email', 'change_email');
CREATE UNIQUE INDEX email_actions_password_reset_key ON email_actions (user_id)
    WHERE purpose = 'reset_password';

-- +goose Down
DELETE FROM email_actions WHERE purpose = 'reset_password';
DROP INDEX email_actions_password_reset_key;
DROP INDEX email_actions_user_key;
CREATE UNIQUE INDEX email_actions_user_key ON email_actions (user_id) WHERE user_id IS NOT NULL;
ALTER TABLE email_actions DROP CONSTRAINT email_actions_purpose_check;
ALTER TABLE email_actions ADD CONSTRAINT email_actions_purpose_check
    CHECK (purpose IN ('register', 'verify_email', 'change_email'));
