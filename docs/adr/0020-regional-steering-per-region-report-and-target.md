# ADR 0020: regional steering: a per-region report and target

## Status

Proposed (2026-12-04). Amends ADR 0013 section 3 (the report list) with one route and
refers to ADR 0014 without changing it: the `SourcingPolicy` document, `PUT /sourcing-policy`,
the search and the ranking are untouched. Additive: no integration payload, no AsyncAPI
document, no OLTP table, no existing report field. One analytical migration
(`0003_decision_policy_columns`), one new report route, two new reports-process settings.

## Context

The cross-region surcharge (`crossRegionSurchargeCents`, ADR 0014) is the lever that steers a
release toward a node in the destination's region. Until now nothing measured whether it
works, or what it costs:

1. `GET /reports/sourcing-mix` gives `inRegionShare` per UTC day, network wide, and
   `GET /reports/cost-to-serve` gives `costPerUnitCents` per day, network wide. Neither
   splits by region (ADR 0013 section 3), so a region below its goal is invisible and the
   cost of steering it cannot be read.
2. The decision fact carries what a per-region split needs: `destination_region_id`,
   `in_region`, `estimated_cost_cents`, `units`, `decided_at`. It does not store
   `policy_version` or `effective_cost_cents`, although `FulfillmentSourcingDecided`
   carries both (ADR 0014 point 7), so the effect of a policy `PUT` cannot be sliced.
3. The surcharge is one integer for the whole network (ADR 0014 point 1: every policy field
   is an integer). A target per region is a map, and would break that rule.

## Decision

1. **One route**, `GET /reports/regional-steering?from=&to=&bucket=week|day`, served by
   `cmd/os-reports` (camelCase, `x-pagination-exempt: report`, the range rules of ADR 0013).
   `bucket` is an ISO week (Monday 00:00 UTC) or a UTC day, default `week`. One row per
   (bucket, `destinationRegionId`) plus one network row per bucket with
   `destinationRegionId: null`. A partial bucket at the edges of the range is returned whole:
   the reader is asked for the whole buckets (`report.RegionalWindow`).
2. **Row fields**: `releases`, `inRegionReleases`, `crossRegionReleases`,
   `unknownRegionReleases`, `inRegionShare` (null without a known-region release),
   `targetShare` (null without a target), `gapPoints` (target minus share, in percentage
   points, null when either is null), `costPerUnitCents` (complete decisions, the LAST
   decision of each assignment as ADR 0013 cost-to-serve), `inRegionCostPerUnitCents`,
   `crossRegionCostPerUnitCents`, `inRegionPremiumCentsPerUnit` (in-region minus cross-region,
   null unless both exist, negative when in-region is cheaper) and `policyVersions` (the
   distinct versions read by the decisions of the row). A decision with an unknown
   destination region has no region row: it counts in the network row only.
3. **Projection**: migration `0003_decision_policy_columns` adds `policy_version INTEGER NULL
   (>= 1)` and `effective_cost_cents BIGINT NULL (>= 0)` to `sourcing_decisions`, filled by the
   projector from the two optional fields of `FulfillmentSourcingDecided`. Rows projected
   before the migration stay NULL until the projector's earliest-offset replay upserts them
   (the same rule as ADR 0018). A `policyVersion` below 1 or a negative `effectiveCostCents` is
   deterministic poison (the AsyncAPI minimums) and is dead-lettered.
4. **Pure assembly** in `internal/analytics/report/regional*.go`: shares, premium, gap and
   the week bucketing are functions there; SQL only counts and sums, bucketing the UTC
   `decided_at` with `date_trunc`. One contract suite runs on the in-memory twin and Postgres.
5. **Targets are reports-process settings, not policy**: `IN_REGION_TARGETS`
   (`regionId=bps` pairs, comma separated, basis points 0..10000) and
   `IN_REGION_TARGET_DEFAULT_BPS` (the target of the regions not listed and of the network
   row). Both default to empty: no target line (opt-in, today's behaviour). A malformed value
   refuses the start of `os-reports`. They are chart values
   (`analytics.reports.inRegionTargets`, `inRegionTargetDefaultBps`), rendered in the reports
   Deployment.
6. **The surcharge value stays an operator `PUT`**, after the report has data. Rule of thumb,
   also the runbook note of the report: with at least 4 weeks of the route, take per
   destination region the `inRegionPremiumCentsPerUnit`; a surcharge S at or above the premium
   flips a cross-region winner to in-region when the only difference is cost. Start at half the
   median positive premium over the regions below target, re-read after 2 weeks, raise in steps.
   A single network-wide number is all the policy can hold; per-region surcharges are not in
   scope.
7. **Selection bias, stated on the route**: at surcharge 0 the cross-region winners are the
   cheap ones, so a premium measured before the change understates the cost of forcing
   in-region for the rest.
8. **Why the target is not in the policy**: the policy document is "every field an integer"
   (ADR 0014 point 1) and is versioned and published as a fact. A target is a goal of the
   reporting process, changes without a sourcing consequence, and a map would break the
   document's shape. Changing it must not mint a policy version.
9. **No new pod, no new event, no consumer**: the route is served by the existing
   `order-sourcing-reports`; `SourcingPolicyPublished` stays acknowledged and not projected.
   No money enters the network: the report shows cents already in the policy and the decisions.

## Alternatives weighed

- **A target map in `SourcingPolicy`.** Rejected (point 8).
- **Extend `sourcing-mix` and `cost-to-serve` with a region dimension.** Rejected: both are per
  UTC day with fixed shapes consumers pin; a region dimension changes the meaning of every
  existing row. One new route leaves them alone.
- **Per-region surcharge.** Deferred: a policy redesign (a map), later wave.
- **Read the policy from the OLTP database to slice by version.** Rejected: the reports
  process reads only the analytical database (ADR 0013 section 5); the version is on the fact.

## Consequences

- Operators see, per week and region, the gap to the target and the premium the surcharge has
  to beat, then read the effect of a `PUT` by `policyVersions`.
- Pinned copies of `apis/openapi.yaml` (warehouse-docs `network/apis/order-sourcing/`, the
  ecosystem service copy, the generated REST reference) change; the change is additive.
- warehouse-infra needs the two values under `analytics.reports` (default empty) before a
  target line shows; applying them waits for the owner.
- Decisions projected before migration 0003 have no policy version until the replay: the
  `policyVersions` of an old bucket is empty.
