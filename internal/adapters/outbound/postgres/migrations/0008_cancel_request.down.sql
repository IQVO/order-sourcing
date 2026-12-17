DROP INDEX IF EXISTS assignments_cancel_request_idx;
ALTER TABLE assignments
    DROP COLUMN IF EXISTS cancel_answered,
    DROP COLUMN IF EXISTS cancel_requested_at,
    DROP COLUMN IF EXISTS cancel_request_reason;
