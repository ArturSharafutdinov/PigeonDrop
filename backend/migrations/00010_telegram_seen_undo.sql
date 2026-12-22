-- +goose Up
-- Pressing "Seen" no longer deletes the recording's messages from the chat at once: it schedules the deletion a few
-- seconds ahead and turns the buttons into "Undo", so that a press by mistake can be taken back. The deletion is kept
-- here, not in memory, so that a restart does not lose it.
--
-- seen_state: NULL (nothing scheduled), scheduled (the messages are deleted when seen_until passes; "Undo" cancels it),
-- deleting (a worker has taken it and is deleting; "Undo" is too late; when seen_until, the worker's lease, passes, another
-- worker takes it again), deleted (done).
ALTER TABLE telegram_deliveries
    ADD COLUMN seen_state text CHECK (seen_state IN ('scheduled', 'deleting', 'deleted')),
    ADD COLUMN seen_until timestamptz,
    ADD CONSTRAINT telegram_deliveries_seen_until CHECK ((seen_state IN ('scheduled', 'deleting')) = (seen_until IS NOT NULL));

CREATE INDEX telegram_deliveries_seen_due ON telegram_deliveries (seen_until) WHERE seen_state IN ('scheduled', 'deleting');

-- +goose Down
DROP INDEX telegram_deliveries_seen_due;
ALTER TABLE telegram_deliveries
    DROP CONSTRAINT telegram_deliveries_seen_until,
    DROP COLUMN seen_until,
    DROP COLUMN seen_state;
