-- ADR 0023: the cancel request passed on to the vendor of a RELEASED group.
-- cancel_requested_at NULL means no request; cancel_answered guards a second
-- answer. Every column is additive with a default, so a row written before the
-- migration reads as "no request".
ALTER TABLE assignments
    ADD COLUMN cancel_request_reason text        NOT NULL DEFAULT '',
    ADD COLUMN cancel_requested_at   timestamptz NULL,
    ADD COLUMN cancel_answered       boolean     NOT NULL DEFAULT false;

-- The stale requests the queue sweep answers: pending requests by instant.
CREATE INDEX assignments_cancel_request_idx
    ON assignments (cancel_requested_at, assignment_id)
    WHERE state = 'RELEASED' AND cancel_requested_at IS NOT NULL AND NOT cancel_answered;
