# ADR 0024: The vendor's cancel answers are consumed; the cancel handshake is on by default

## Status

Accepted (2026-12-13). Amends [ADR 0023](./0023-cancel-request-passed-on-to-the-vendor.md).

## Context

ADR 0023 passed the cancel of a RELEASED vendor group on to the vendor (`FulfillmentCancelRequested`)
behind `VENDOR_CANCEL_HANDSHAKE`, off by default, because nothing answered the request: only the
acceptance, a rejection, an expiry or the answer timeout decided it. vendor-connectivity now answers
it (its ADR 0017) on `retailnetwork.vendor-connectivity.events`:

- `PurchaseOrderCancelled` `{poNumber, assignmentId, releaseNo, reason}` when the purchase order was
  still ISSUED (or its acknowledgement failed while the request was held);
- `PurchaseOrderCancelRefused` `{poNumber, assignmentId, releaseNo, state, reasonCode=CANCEL_AFTER_ACKNOWLEDGEMENT}`
  once, after the acceptance. A refusal is final and only follows an acceptance; while the order is
  ACK_PROCESSING the answer is deferred until the acknowledgement settles.

## Decision

- The vendor-connectivity consumer (group `VENDOR_CONNECTIVITY_CONSUMER_GROUP`) handles both types
  through one use case, `AnswerCancelRequest`, matched on (`assignmentId`, `releaseNo`) against the
  request pending on the pending release:
  - `PurchaseOrderCancelled` cancels the group as an immediate cancel would: CANCELLED,
    `FulfillmentCancelled` with the request's reason, the request answered, never re-sourced.
  - `PurchaseOrderCancelRefused` locks the group and raises `FulfillmentLocked` and the existing
    `FulfillmentCancelRefused` with reason `CANCEL_AFTER_ACKNOWLEDGEMENT` (as the acceptance does,
    ADR 0023), so customer-ordering's RefuseGroupCancellation path applies. Normally the acceptance
    arrived first and already answered the request; the refusal then changes nothing.
  - An answer with no request pending on that release (none made, already answered by the acceptance,
    a refusal of the vendor or the answer timeout, or another `releaseNo`) changes nothing and is logged.
    An unknown assignment is acknowledged like every other partner event.
  - A redelivery is skipped by the inbox (CloudEvents `id`); a second answer finds the request answered.
- The sweep's `VENDOR_CANCEL_ANSWER_TTL` path stays as the safety net for an answer that never comes.
- `VENDOR_CANCEL_HANDSHAKE` defaults to `true` in the binary and in the chart (rendered at the binary
  default); `false` restores the immediate cancel. `FulfillmentCancelRequested` loses its
  `x-no-consumer-reason`: vendor-connectivity consumes it.

## Consequences

- The "acceptance after cancellation" residual is closed for vendor groups by default: the cancel of a
  RELEASED vendor group waits for the vendor.
- A cancel the vendor grants after the answer timeout already cancelled the group is a no-op here; the
  purchase order is cancelled on the vendor side as well.
- A refusal arriving after the answer timeout already cancelled the group is the remaining gap: the vendor
  will ship a group this context cancelled. It changes nothing here, is logged as a WARN and counted in
  `ordersourcing_cancel_answer_contradicting_total{answer="REFUSED"}` (a vendor cancel of a committed group
  counts as `answer="GRANTED"`); keep `VENDOR_CANCEL_ANSWER_TTL` above the vendor's answer time.
- When a refusal locks the group (its acceptance was lost), `lockedAt` is the consumer's clock at the refusal,
  not the vendor's acceptance time, which the refusal does not carry.
- Deploying the chart default with an image older than this change still works: the old binary parses
  `true` and answers the requests by acceptance, rejection, expiry or the timeout.
- vendor-connectivity can drop `x-no-consumer-reason` from `PurchaseOrderCancelled` and
  `PurchaseOrderCancelRefused` (follow-up in that repository).
