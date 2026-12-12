# ADR 0004: CloudEvents envelope and type catalogue

## Status

Accepted (2026-10-23).

## Context

Every Kafka message in the retail network is a CloudEvents 1.0 event in structured
mode (retail-network-docs `model/model.yaml` `conventions.cloudevents`; the repo
rule `.claude/rules/fleet/cloudevents.md`). This ADR is the catalogue of every
type order-sourcing publishes. `TestEventCatalogueMatchesContract` checks it
against `apis/asyncapi.yaml`. The consumed types are listed in ADR 0003.

## Decision

### Envelope

- `specversion` `1.0`; `id` a UUID persisted with the outbox row (stable across
  relay retries; consumers dedupe on it); `source`
  `/retailnetwork/order-sourcing`; `subject` the `assignmentId`; `time` the
  instant the change was committed, in UTC; `datacontenttype`
  `application/json`; `dataschema`
  `urn:retailnetwork:order-sourcing:<stream>:<EventName>:v1`.
- Kafka value = the JSON event format; header
  `content-type: application/cloudevents+json; charset=UTF-8`; Kafka key = the
  subject, so all events of one assignment stay ordered on one partition.
- `data` is camelCase; optional fields are omitted when unset; arrays are always
  present; timestamps are RFC 3339 UTC.
- Built and decoded only through `internal/adapters/kafka/cloudevents`.
- `<entity>` is the raising aggregate, lowercase, no separators: `assignment`
  for every event but one; `policy` for `SourcingPolicyPublished` (ADR 0014),
  whose subject and Kafka key are the constant `policy`. Tier is `commerce`.

### Published types

Eight types go to `retailnetwork.order-sourcing.events`. `FulfillmentQueued` and
`FulfillmentDelivered` are analytics only in the model (consumers: analytics
only), so by `conventions.analytics_rule` they go ONLY to
`retailnetwork.order-sourcing.analytics` (assumption A2 of ADR 0002) and never to
the events topic. `FulfillmentSourcingDecided` (ADR 0013) is analytics only too:
raised with every `FulfillmentReleasedToNode`, in the same transaction, with its
own id, ONLY on the analytics topic. `SourcingPolicyPublished` (ADR 0014) is
analytics only as well, raised by `PUT /sourcing-policy`. ADR 0015 adds three
types: `FulfillmentReleaseWithdrawn` on the events topic and the analytics-only
`AssignmentsConsolidated` and `AssignmentsDeconsolidated`. ADR 0023 adds
`FulfillmentCancelRequested` on the events topic.

```text
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentQueued stream: analytics
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentReleasedToNode stream: events
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentSourcingDecided stream: analytics
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentReassigned stream: events
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentLocked stream: events
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentShipped stream: events
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentDelivered stream: analytics
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentUnsourceable stream: events
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentCancelled stream: events
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentCancelRefused stream: events
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentConstraintRevised stream: events
type: com.retailnetwork.commerce.order-sourcing.policy.SourcingPolicyPublished stream: analytics
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentReleaseWithdrawn stream: events
type: com.retailnetwork.commerce.order-sourcing.assignment.AssignmentsConsolidated stream: analytics
type: com.retailnetwork.commerce.order-sourcing.assignment.AssignmentsDeconsolidated stream: analytics
type: com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentCancelRequested stream: events
```

| Event | Raised when | `data` |
|---|---|---|
| `FulfillmentQueued` | QueueAssignment is saved | `{assignmentId, orderId, groupNo, promiseId, deliverByLatest, lines[{lineNo, catalogItemId, quantity}]}` |
| `FulfillmentReleasedToNode` | ReleaseToNode: QUEUED to RELEASED | `{assignmentId, releaseNo, orderId, groupNo, nodeId, pickupDepartureId, requiredShipBy, promisedDeliverByLatest, tier, lines[{catalogItemId, listingId, ownerRef?, quantity}], estimatedCostCents?, policyVersion?, effectiveCostCents?}` (`?` = optional and omitted: `ownerRef` when operator-owned, ADR 0012; `estimatedCostCents` when incomplete, ADR 0011; `policyVersion` when no sourcing policy version was published and `effectiveCostCents` unless a surcharge changed the cost, ADR 0014; `members[{assignmentId, orderId, groupNo, promiseId}]` and the per-line `assignmentId` only on a merged release, ADR 0015) |
| `FulfillmentSourcingDecided` | ReleaseToNode, with every `FulfillmentReleasedToNode` (analytics only, ADR 0013) | `{assignmentId, orderId, groupNo?, releaseNo, nodeId, nodeRegionId?, destinationRegionId?, inRegion?, legs, estimatedCostCents?, costComplete, units, candidateCount, decidedAt, policyVersion?, effectiveCostCents?}` (regions omitted when unknown, `inRegion` when either is; `estimatedCostCents` present exactly when `costComplete`, ADR 0011; `policyVersion` and `effectiveCostCents` as on the release, ADR 0014; `carrierAssignmentId` on a follower and `consolidatedCount` on every merged member, ADR 0015) |
| `FulfillmentReassigned` | the candidate node changes | `{assignmentId, fromNodeId, toNodeId, reason, assignmentVersion}` |
| `FulfillmentLocked` | LockAssignment: RELEASED to LOCKED | `{assignmentId, orderId, groupNo, promiseId, nodeId, pickupDepartureId, lockedAt, lockReason, consolidatedInto?, mergedAssignmentIds?[]}` (promiseId, groupNo, orderId: contracts-delta E1; the two optional fields only on a merged member, ADR 0015) |
| `FulfillmentShipped` | MarkShipped: LOCKED to SHIPPED | `{assignmentId, orderId, groupNo, nodeId, trackingNumbers[], shippedAt}` |
| `FulfillmentDelivered` | MarkDelivered: the last package is delivered | `{assignmentId, orderId, groupNo, deliveredAt}` |
| `FulfillmentUnsourceable` | the candidate set is empty | `{assignmentId, orderId, groupNo, promiseId, excludedNodes[{nodeId, reason}], reason}` |
| `FulfillmentCancelled` | CancelAssignment before the lock | `{assignmentId, orderId, groupNo, reason}` |
| `FulfillmentCancelRefused` | a cancel request after the lock (E11) | `{assignmentId, orderId, groupNo, reason}` |
| `FulfillmentConstraintRevised` | ApplyRevisedPromise (E12) | `{assignmentId, revisionNo, deliverByLatest}` |
| `SourcingPolicyPublished` | `PUT /sourcing-policy` stores version n+1 (analytics only, ADR 0014) | `{version, crossRegionSurchargeCents, maxCostDeviationPercent, consolidationMaxAssignments, publishedAt}` (subject and key = `policy`; `consolidationMaxAssignments` 0..10, ADR 0015) |
| `FulfillmentReleaseWithdrawn` | a promise revision dissolves a merged release (ADR 0015) | `{assignmentId, releaseNo, orderId, groupNo, reason, withdrawnAt}` (subject = the carrier; `reason` is `PROMISE_REVISED`) |
| `AssignmentsConsolidated` | ReleaseToNode releases a merged package (analytics only, ADR 0015) | `{carrierAssignmentId, releaseNo, nodeId, memberCount, units, members[{assignmentId, orderId, groupNo, promiseId, units}], consolidatedAt}` (subject = the carrier) |
| `FulfillmentCancelRequested` | CancelAssignment on a group RELEASED to a vendor node while the vendor cancel handshake is on (ADR 0023) | `{assignmentId, releaseNo, orderId, groupNo, reason}` |
| `AssignmentsDeconsolidated` | a merged release is dissolved (analytics only, ADR 0015) | `{carrierAssignmentId, releaseNo, reason, triggerAssignmentId?, memberAssignmentIds[], deconsolidatedAt}` (subject = the carrier; `reason` is `PROMISE_REVISED`, `PURCHASE_ORDER_REJECTED` or `PURCHASE_ORDER_EXPIRED`) |

Payload rules:

- The `data` field lists are the model's `publishes[].data` lists plus the
  additions of contracts-delta (E1, E11, E12). Wire types are recorded in
  `apis/asyncapi.yaml`.
- Reason vocabularies (the model leaves them open, ADR 0002 A14):
  `FulfillmentReassigned.reason` is one of `REOPTIMISED`, `RELEASE_RECHECK`,
  `PURCHASE_ORDER_REJECTED`, `PURCHASE_ORDER_EXPIRED`, `PROMISE_REVISED`,
  `CONSOLIDATION_WITHDRAWN` (ADR 0015);
  `FulfillmentLocked.lockReason` is `PURCHASE_ORDER_ACCEPTED`;
  `FulfillmentUnsourceable.reason` is `NO_CANDIDATE` or `NODE_REFUSED`;
  `FulfillmentCancelRefused.reason` is `CANCEL_AFTER_LOCK`, or `CANCEL_WHILE_MERGED`
  for a member of a live merge that is not yet locked (ADR 0015), or
  `CANCEL_AFTER_ACKNOWLEDGEMENT` when the vendor accepted the purchase order while
  a cancel request waited for its answer (ADR 0023).
- A breaking payload change is a new `.v2` type and dataschema, never a
  mutation of v1.

## Consequences

- Consumers need nothing but this catalogue and `apis/asyncapi.yaml`; there is
  no shared Go code.
- Adding a published type requires a line here in the same commit as its
  asyncapi message, or the architecture fitness test fails.
