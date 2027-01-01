-- +goose Up
-- Whose turn it is in the speech recognition queue, and how much each account has used today. One recording is recognized
-- at a time, so without this one busy watch holds up everybody. Kept here and not counted from the recordings, because
-- a recording that was deleted has been recognized all the same.
CREATE TABLE recognition_accounts (
    user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    last_at timestamptz NOT NULL,
    day date NOT NULL,
    audio_ms bigint NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE recognition_accounts;
