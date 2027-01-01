-- The accounts' keys, and the pass that encrypts what was stored in the clear (internal/seal).

-- name: GetAccountKey :one
SELECT wrapped_key, master_id FROM account_keys WHERE user_id = $1;

-- Does nothing when the account has a key already: the first one stays, whoever made it.
-- name: PutAccountKey :exec
INSERT INTO account_keys (user_id, wrapped_key, master_id, created_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO NOTHING;

-- name: RewrapAccountKey :exec
UPDATE account_keys SET wrapped_key = sqlc.arg(wrapped_key), master_id = sqlc.arg(master_id)
WHERE user_id = sqlc.arg(user_id) AND master_id = sqlc.arg(old_master_id);

-- name: ListAccountKeysOfOtherMasters :many
SELECT user_id, wrapped_key, master_id FROM account_keys WHERE master_id <> sqlc.arg(master_id) ORDER BY user_id;

-- name: CountAccountKeysByMaster :many
SELECT master_id, count(*)::bigint AS total FROM account_keys GROUP BY master_id;

-- name: ListPlainMessages :many
SELECT id, user_id FROM messages WHERE NOT encrypted AND id > sqlc.arg(after) ORDER BY id LIMIT sqlc.arg(max_rows);

-- The row stays locked while the file is replaced: a deletion that comes meanwhile waits, and then removes the new file.
-- No row: deleted, or encrypted, since it was listed.
-- name: LockPlainMessage :one
SELECT id FROM messages WHERE id = $1 AND NOT encrypted FOR UPDATE;

-- name: MarkMessageEncrypted :exec
UPDATE messages SET encrypted = true WHERE id = $1;

-- name: ListPlainTranscripts :many
SELECT t.message_id, m.user_id
FROM transcriptions t
JOIN messages m ON m.id = t.message_id
WHERE t.text IS NOT NULL AND NOT t.text_encrypted AND t.message_id > sqlc.arg(after)
ORDER BY t.message_id LIMIT sqlc.arg(max_rows);

-- name: LockPlainTranscript :one
SELECT text FROM transcriptions WHERE message_id = $1 AND text IS NOT NULL AND NOT text_encrypted FOR UPDATE;

-- name: EncryptTranscript :exec
UPDATE transcriptions SET text = sqlc.arg(text)::text, text_encrypted = true WHERE message_id = sqlc.arg(message_id);

-- name: CountEncrypted :one
SELECT (SELECT count(*) FROM messages)::bigint AS recordings,
       (SELECT count(*) FROM messages WHERE encrypted)::bigint AS recordings_encrypted,
       (SELECT count(*) FROM transcriptions WHERE text IS NOT NULL)::bigint AS transcripts,
       (SELECT count(*) FROM transcriptions WHERE text IS NOT NULL AND text_encrypted)::bigint AS transcripts_encrypted;

-- Everything there is to open, for the operator's check.
-- name: ListMessagesToCheck :many
SELECT m.id, m.user_id, m.bytes_received, m.encrypted, t.text, COALESCE(t.text_encrypted, false)::boolean AS text_encrypted
FROM messages m
LEFT JOIN transcriptions t ON t.message_id = m.id
WHERE m.id > sqlc.arg(after) ORDER BY m.id LIMIT sqlc.arg(max_rows);
