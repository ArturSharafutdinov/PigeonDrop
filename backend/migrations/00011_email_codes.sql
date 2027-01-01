-- +goose Up
-- Codes sent by email: to confirm the address of a new account (register) and to set a new password without the old one
-- (reset). One per address and purpose: asking again replaces it. Only a hash of the code is stored. There is no
-- reference to users on purpose: a new account does not exist yet when its code is sent.
CREATE TABLE email_codes (
    purpose text NOT NULL CHECK (purpose IN ('register', 'reset')),
    email text NOT NULL,
    code_hash bytea NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (purpose, email)
);

CREATE INDEX email_codes_expires ON email_codes (expires_at);

-- +goose Down
DROP TABLE email_codes;
