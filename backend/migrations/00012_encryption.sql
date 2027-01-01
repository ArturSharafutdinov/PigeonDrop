-- +goose Up
-- Encryption of recordings and transcripts (internal/seal). Every account has a random key of its own, stored here
-- encrypted with the master key, which is only in the server's environment. master_id says which master key it was, so
-- that a wrong one is noticed at start and not when somebody wants to hear a recording.
CREATE TABLE account_keys (
    user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    wrapped_key bytea NOT NULL,
    master_id bytea NOT NULL,
    created_at timestamptz NOT NULL
);

-- False for what was stored before encryption was switched on; a background pass takes care of it.
ALTER TABLE messages ADD COLUMN encrypted boolean NOT NULL DEFAULT false;
-- When true, text holds the encrypted text in base64.
ALTER TABLE transcriptions ADD COLUMN text_encrypted boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE transcriptions DROP COLUMN text_encrypted;
ALTER TABLE messages DROP COLUMN encrypted;
DROP TABLE account_keys;
