# ADR 0021: KPI baseline v3 on the regional steering report

## Status

Accepted (2026-12-04). Extends ADR 0020 (the regional steering route) and ADR 0013 (the analytics
read side); the single-node rule sits beside ADR 0018 (shipments per order), it does not replace
it. Additive: the same route gets more fields. No new route, no integration payload, no
AsyncAPI document, no OLTP table, no analytical migration and no new setting. Implemented on `develop` (status updated 2026-12-18 from Proposed; see commit d3a1593).

## Context

KPI baseline v3 (N0.3) asks for a weekly network line: in-region share and cost per unit per
region against a target, the share of orders fulfilled whole from one node, and the fast-node
assortment hit rate. Three of those measures are already on ADR 0020's route or derivable from
the facts the read model holds: `sourcing_decisions` (`order_id`, `node_id`, `decided_at`,
`destination_region_id`, the last decision per assignment) and `queued_groups` (one row per
group of every order, ADR 0013). The delivery-promise context is not touched: in-region share,
cost per unit and the node set of an order are decided at release, here.

The fast-node assortment hit rate is not computable: the decision fact has neither the promise
tier nor the node subtype, and the assortment plan it would be measured against (F27) does not
exist on develop.

## Decision

1. **Same route, more fields, never a sibling route.** Each row of
   `GET /reports/regional-steering` (same key: bucket and `destinationRegionId`) gains:
   - `ordersSourced`: orders whose every group has a decision, bucketed by the `decidedAt` of
     the order's FIRST decision (as ADR 0018) and attributed to that decision's destination
     region. "Every group has a decision" is: assignments with a decision >= groups queued for
     the order (`queued_groups`); an order with no queued row projected counts as complete.
     Orders still partly queued are left out until complete.
   - `singleNodeOrders` and `singleNodeOrderShare` (null when `ordersSourced` is 0): of those,
     the orders whose LAST decision of each assignment (highest `releaseNo`) names exactly one
     distinct `nodeId`. A follower of a merged release carries its carrier's node (ADR 0015) and
     adds none. Distinct nodes, not shipments: ADR 0018 counts shipments (a physical package)
     and rejected distinct nodes as the definition of a split shipment; this measure asks the
     other question (how many origins an order touched), so the two can differ for an order
     shipped from one node in two packages.
   - `unsourceableOrders`: distinct orders with a `FulfillmentUnsourceable` declaration in the
     bucket. A declaration carries no region, so the value is on the network row only and `null`
     on a region row. Such an order never completes, so it is not in `ordersSourced`: the
     share is over sourced orders, `unsourceableOrders` sits beside it (the denominator question
     is decided: unsourceable orders are not counted as misses).
   - `trailing4wCostPerUnitCents`: the same region's (or the network's) cost per unit over the
     4 buckets before this one, the unit-weighted mean (sum of cents / sum of units). It is
     the "target line" for cost: no money target is declared anywhere. It is `null` unless
     each of the 4 buckets has a complete estimate. `costVsTrailingPercent` is
     (own - trailing) / trailing in percent, `null` unless both exist and the baseline is not 0.
     With `bucket=day` the 4 buckets are 4 days; the field name keeps `4w` for the default week.
   - `fastNodeHitRate`: always `null`. Its definition for the later step: among sourced orders
     whose promise tier is SAME_DAY, the share released whole from one node of subtype
     `SUB_SAME_DAY` or `MICRO`. It needs two nullable columns (`tier`, `node_subtype`) filled from
     two optional fields of `FulfillmentSourcingDecided` that F32 adds, and the F27 assortment.
     The field ships now so the schema does not change when they land.
2. **The reader is asked for 4 more buckets** before the first requested one
   (`report.RegionalWindow`), so the baseline of the first row exists; rows before the range
   are dropped by the assembly. The window method count grows by two reader methods,
   `RegionalOrders` and `UnsourceableOrders`; SQL counts only, the rules (`OrderComplete`,
   `IsSingleNode`, the trailing mean, the shares) are pure functions in
   `internal/analytics/report`, on both twins, one contract suite.
3. **Weekly is the `bucket=week` parameter**, not a scheduled publication: a published report
   would be a producer event with no consumer (fleet rule 11).
4. **No money enters the network**: the trailing baseline is a mean of cents already on the
   decisions, not a declared target.

## Consequences

- One call (`bucket=week`) answers the weekly network line: the row with
  `destinationRegionId: null` is the network.
- A value before the first 4 buckets of data is `null`, never 0.
- Pinned copies of `apis/openapi.yaml` and the generated REST reference change; additive.
- `fastNodeHitRate` waits for F27 and F32; until then it is `null` on every row.
