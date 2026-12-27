---
id: index
title: Architecture decision records
sidebar_label: ADR index
slug: /
sidebar_position: 0
---

# Architecture decision records

The decisions of `order-sourcing`, in the order they were taken. The ADR bodies
are immutable; a changed decision gets a new ADR that supersedes the old one.
The *Status* column is copied from each ADR's own `## Status` section.

| ADR | Title | Status |
| --- | --- | --- |
| [0001](./0001-order-sourcing-bounded-context.md) | Order Sourcing is a bounded context of the retail network | Accepted (bootstrap) |
| [0002](./0002-aggregates-invariants-and-assumptions.md) | the FulfillmentAssignment aggregate, its invariants and the assumptions the model left open | Accepted (2026-10-23) |
| [0003](./0003-consumed-contracts-and-local-read-models.md) | consumed contracts, local read models and relationships | Accepted (2026-10-23) |
| [0004](./0004-cloudevents-envelope-and-type-catalogue.md) | CloudEvents envelope and type catalogue | Accepted (2026-10-23) |
| [0005](./0005-outbox-relay-attempt-cap-sweep-and-shutdown.md) | outbox relay, attempt cap, queue sweep and shutdown order | Accepted (2026-10-23) |
| [0006](./0006-mcp-server-adoption.md) | a read-only MCP server | Accepted (2026-10-24) |
| [0007](./0007-console-remote.md) | a web console remote | Accepted (2026-10-24) |
| [0008](./0008-fleet-observability-standard.md) | the fleet observability standard (logs, metrics, traces) | Accepted (2026-10-26) |
| [0009](./0009-a2a-inbound-adapter.md) | an A2A inbound adapter (read-only) | Accepted (2026-10-29) |
| [0010](./0010-adopt-the-fleet-rest-api-guideline.md) | adopt the fleet REST API guideline (noun routes, global idempotency key, 409 reuse, keyset paging) | Accepted (2026-11-01) |
| [0011](./0011-money-denominated-assignment-cost.md) | the money-denominated AssignmentCost (planner-declared cents, ordinal penalties demoted to tie-breakers) | Accepted (2026-11-05) |
| [0012](./0012-owner-aware-availability-and-sourcing.md) | Owner-aware availability and sourcing | Accepted (2026-11-08) |
| [0013](./0013-analytics-read-side-and-the-sourcing-decision-fact.md) | Analytics read side and the sourcing-decision fact | Accepted (2026-11-09) |
| [0014](./0014-a-versioned-sourcing-policy.md) | a versioned sourcing policy (cross-region surcharge, regional cost-deviation budget) | Accepted (2026-11-09) |
| [0015](./0015-carrier-and-follower-consolidation-at-release.md) | carrier and follower consolidation at release (CONSOLIDATED groups only, cancel refused while merged) | Accepted (2026-11-10) |
| [0016](./0016-consolidated-delivery-day-search-and-latest-pickup-hold.md) | the CONSOLIDATED delivery day: window start bounds the search, latest-pickup hold | Accepted (2026-11-10) |
| [0017](./0017-carbon-emission-estimate.md) | the carbon estimate of a released path (planner-declared gCO2e beside the cents, ranking unchanged) | Accepted (2026-11-14) |
| [0018](./0018-split-shipment-rate-on-the-sourcing-mix-report.md) | the split-shipment rate on the sourcing-mix report (shipment groups per sourced order, bounded 1/2/3/4+; no collection-point counter) | Accepted (2026-11-18) |
| [0019](./0019-every-problem-type-has-a-replay-class.md) | every problem type has a replay class; a retryable refusal is not stored under its Idempotency-Key | Accepted (2026-11-20) |
| [0020](./0020-regional-steering-per-region-report-and-target.md) | regional steering: a per-region report (in-region share against a target, cost per unit, in-region premium) and the policy columns on the decision fact | Accepted (2026-12-04) |
| [0021](./0021-kpi-baseline-v3-on-the-regional-steering-report.md) | KPI baseline v3 on the regional steering report (single-node order share, unsourceable orders, trailing cost line; fast-node hit rate stays null) | Accepted (2026-12-04) |
| [0022](./0022-agent-authority-levels-on-every-mcp-tool-and-a2a-skill.md) | Agent authority levels on every MCP tool and A2A skill (AS-1) | Accepted (2026-12-06) |
| [0023](./0023-cancel-request-passed-on-to-the-vendor.md) | Cancel request passed on to the vendor of a released group | Accepted (2026-12-12), amended by 0024 |
| [0024](./0024-vendor-cancel-answers-consumed-handshake-on-by-default.md) | The vendor's cancel answers are consumed; the cancel handshake is on by default | Accepted (2026-12-13) |
| [0025](./0025-consumer-groups-wait-for-their-topics-before-joining.md) | Consumer groups wait for their topics before joining (the projector waits for both of its topics) | Accepted (2026-12-15) |
| [0026](./0026-observability-standard-v2.md) | Observability standard v2: one HTTP chain, database and producer spans, MCP tool spans, no payload in errors | Accepted (2026-12-25) |
| [0027](./0027-undisrupted-candidates-first-opt-in.md) | Undisrupted candidates first, opt-in | Accepted (2026-12-26) |
