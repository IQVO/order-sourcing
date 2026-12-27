# ADR 0027: undisrupted candidates first, opt-in

## Status

Accepted (2026-12-26). Extends ADR 0011 (the comparator) and ADR 0014 (the policy). Default off.

## Context

node-topology declares disruptions: a scope of nodes, lanes and regions, a span and an expected delay. This context
should prefer a path that avoids them. A penalty in cents would add money nobody declared.

## Decision

1. **Local copy.** `DisruptionDeclared`, `DisruptionRevised` and `DisruptionEnded` are projected into `rm_disruptions`,
   whether or not the lever is on. The newer revision wins; ended is terminal, also when it arrives first.
2. **Lever.** `SourcingPolicy` gains `avoidDisrupted` (default false, omitted from the wire when false). A publish is the
   whole document, so an omitted field switches it off.
3. **Order.** With the lever on: budget tier, then undisrupted before disrupted, then the money and the existing
   tie-breaks. The budget stays relative to the cheapest candidate, disrupted or not. No money field changes.
4. **Never excludes.** A disrupted only candidate is still chosen. Hard stops remain `NodeSuspended` and `LaneClosed`.
5. **Match.** A path is disrupted when the span `[startsAt, endsAt)` overlaps the time the path uses the element: the
   pickup node from the start of handling to the departure; a lane from departure to arrival; a sort node from arrival
   to the onward departure; the delivery station from arrival to the end of the wave. A region covers its member nodes,
   and the destination area's region from arrival to the end of the wave.

## Consequences

- The expected delay is not used: the ordering is ordinal and arrival times are unchanged.
- The preference ranks the options the search already builds, one per node and pickup departure. The onward legs and
  the delivery wave of one option are still the cheapest and earliest, so an undisrupted alternative behind the same
  pickup is not searched. Deferred.
