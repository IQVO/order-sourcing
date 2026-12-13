# ADR 0023: Cancel request passed on to the vendor of a released group

## Status

Accepted (2026-12-12). Behind `VENDOR_CANCEL_HANDSHAKE` (default `false` here; amended by
[ADR 0024](./0024-vendor-cancel-answers-consumed-handshake-on-by-default.md): the vendor's answers are
consumed and the default is `true`).

## Context

A `CustomerOrderCancelled` on a RELEASED group cancels it at once (`FulfillmentCancelled`), while
vendor-connectivity may already hold an acknowledged purchase order for it. The customer then sees a
cancel the vendor never agreed to.

## Decision

- The Assignment carries a `CancelRequest{reason, requestedAt, answered}` flag. It is not a new state.
- With the handshake on, cancelling a RELEASED, unmerged group whose pending release sits on a VENDOR
  node records the request, keeps the state RELEASED and raises
  `com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentCancelRequested`
  `{assignmentId, releaseNo, orderId, groupNo, reason}` (Kafka key `assignmentId`). It carries
  `x-no-consumer-reason` until vendor-connectivity consumes it.
- QUEUED and UNSOURCEABLE groups, merge members and non-vendor nodes keep the immediate cancel or refusal.
- While a request is pending:
  - `PurchaseOrderAccepted` locks the group and raises the existing `FulfillmentCancelRefused` with
    reason `CANCEL_AFTER_ACKNOWLEDGEMENT`, so customer-ordering's refusal path applies;
  - `PurchaseOrderRejected` / `PurchaseOrderExpired` cancel the group (`FulfillmentCancelled`); it is
    never re-sourced;
  - the queue sweep grants a request older than `VENDOR_CANCEL_ANSWER_TTL` (default `15m`).
- `answered` guards a second answer. Migration 0008 adds the three columns and a partial index of the
  pending requests.

## Consequences

- With the flag off a cancel is immediate again. The only behaviour left is answering the requests
  recorded while it was on: an acceptance, a refusal, a cancel or the queue sweep still answers a
  pending request. The chart renders both variables at the binary defaults.
- An acceptance arriving after the sweep granted a request by TTL is still the old "acceptance after
  cancellation" residual (`ErrIllegalTransition`, logged) until vendor-connectivity answers the cancel
  request.
- A later change consumes vendor-connectivity's cancel answer and flips the default.
