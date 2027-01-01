-- Codes sent by email (see migration 00011).

-- A new code replaces the one sent before, with its attempts.
-- name: PutEmailCode :exec
INSERT INTO email_codes (purpose, email, code_hash, created_at, expires_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (purpose, email) DO UPDATE
SET code_hash = EXCLUDED.code_hash, attempts = 0, created_at = EXCLUDED.created_at, expires_at = EXCLUDED.expires_at;

-- Counts the attempt and gives the hash to compare with. No row: there is no code, it has expired, or it has been tried
-- too often. Counting first means that attempts made at the same moment cannot share one.
-- name: TryEmailCode :one
UPDATE email_codes
SET attempts = attempts + 1
WHERE purpose = $1 AND email = $2 AND expires_at > sqlc.arg(now)::timestamptz AND attempts < sqlc.arg(max_attempts)::integer
RETURNING code_hash;

-- Spends the code, in the transaction of what it allows. Zero rows: somebody else spent or replaced it meanwhile.
-- name: SpendEmailCode :execrows
DELETE FROM email_codes WHERE purpose = $1 AND email = $2 AND code_hash = $3;

-- name: DeleteEmailCodesOf :exec
DELETE FROM email_codes WHERE email = $1;

-- name: DeleteExpiredEmailCodes :execrows
DELETE FROM email_codes WHERE expires_at <= sqlc.arg(now)::timestamptz;
