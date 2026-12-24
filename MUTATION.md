# Mutation testing

Tool: gremlins v0.6.0, configuration `.gremlins.yaml` (workers 1, timeout-coefficient 30, thresholds
efficacy 95 / mutant-coverage 90). gremlins fails a package when a measured value is `<=` its threshold.

**The thresholds were quoted until this change** (`efficacy: "95"`, `mutant-coverage: "90"`). gremlins v0.6.0
reads a quoted threshold as 0, so the gate never failed. They are now plain numbers with the same values.
Proof that the gate is live: with the new `.gremlins.yaml`, `gremlins unleash ./internal/domain/sourcing` on
origin/develop's code measures 95.00% efficacy and exits 10 (`ERROR: below efficacy-threshold`); on this branch it
measures 96.30% and exits 0. Thresholds are never lowered.

## What runs where

| Job | Target | Packages |
|---|---|---|
| `mutation-fast` (every push / PR, blocking, 30 min) | the loop in `.github/workflows/ci.yml`, same as `make mutation` | every `internal/domain/<pkg>/` (assignment, network, policy, shared, sourcing) and `internal/analytics/report/`, one `gremlins unleash` each, `|| exit 1` |
| `mutation` (weekly schedule / dispatch) | `gremlins unleash ./internal/domain` (as `make mutation-full`) | `./internal/domain` as a whole (the per-package runs above sum to 413 killed / 3 lived / 8 not covered after this change; the whole-tree run itself was not measured here) |

`assignment` is the only class-A (stateful aggregate) package (PBT.md "Model-based coverage"); it was already in
the PR loop, which mutates every domain package, so new packages are gated automatically. This change raised the
job timeout from 15 to 30 minutes and made the loop stop on the first failing package explicitly.

## Per package, before / after

Measured locally on macOS, private GOCACHE, `go clean -testcache` first, `gremlins unleash <pkg>` with the repo's
`.gremlins.yaml`. Before = origin/develop (73ff981), after = this branch.

| Package | Before: killed / lived / not covered; efficacy / coverage | After | Gate 95 / 90 |
|---|---|---|---|
| `internal/domain/assignment` | 259 / 4 / 5; 98.48% / 98.13% | 263 / 0 / 5; 100.00% / 98.13% | pass |
| `internal/domain/network` | 18 / 0 / 0; 100% / 100% | 18 / 0 / 0; 100% / 100% | pass |
| `internal/domain/policy` | 23 / 0 / 0; 100% / 100% | 23 / 0 / 0; 100% / 100% | pass |
| `internal/domain/shared` | 31 / 0 / 0; 100% / 100% | 31 / 0 / 0; 100% / 100% | pass |
| `internal/domain/sourcing` | 76 / 4 / 4; **95.00%** / 95.24% (fails the live gate) | 78 / 3 / 3; 96.30% / 96.43% | pass |
| `internal/analytics/report` | 135 / 3 / 1; 97.83% / 99.28% | 136 / 2 / 1; 98.55% / 99.28% | pass |

The `.gremlins.yaml` comment claimed sourcing 97.7 / 97.8; it measured 95.00 / 95.24 on develop.

Mutants killed by this change:
- assignment `assignment.go:191` (`PolicyVersion > MaxInt32` boundary): `TestCandidateAcceptsTheLargestPolicyVersion`.
- assignment `consolidation.go:81` (`Members[i-1] >= m` boundary): `TestRestoreRefusesARepeatedMember`.
- assignment `consolidation.go:117` (`i == 0 ||` in the merged promised-latest minimum) and `consolidation.go:144`
  (`total > MaxLines` boundary): the upgraded model test (follower deadlines vary; the "full" follower shape makes
  the union exactly MaxLines lines).
- sourcing `consolidate.go:59` (`totalLines(trial) > MaxLines` boundary): `TestMergeAcceptsExactlyMaxLines`.
- sourcing `consolidate.go:116` (not covered before: the de-duplication of the members' excluded nodes in the
  merged search): `TestMergeSearchExcludesEveryMembersNodes`.
- analytics/report `regional_assemble.go:159` changed from LIVED to KILLED with no change in that package: the
  kill depends on the map iteration order that feeds the sort (see below).

## Surviving and not-covered mutants

| Package | File:line | Mutator | Why |
|---|---|---|---|
| sourcing | `paths.go:46:12`, `paths.go:55:13` | INCREMENT_DECREMENT `++` -> `--` | equivalent: `unknown` / `gUnknown` are only ever compared with 0 (`CostComplete: est.unknown == 0`), so counting down marks the estimate incomplete exactly as counting up does |
| sourcing | `paths.go:233:97` | CONDITIONALS_BOUNDARY `w.ID < best.ID` -> `<=` | equivalent: only differs for two waves with the same id and window end, which are the same row |
| sourcing | `rank.go:71:41` (x2) | NOT COVERED | tagless `switch { case ...: }`: the coverage profile does not instrument `case` expressions (HARNESS.md); the branch is tested |
| sourcing | `sourcing.go:24:33` | NOT COVERED | the `const AckBudget = 30 * time.Minute` declaration; constants are not instrumented |
| assignment | `consolidation.go:90-94` (x5) | NOT COVERED | the tagless `switch` of `checkFollowerLink` (the same `case` artefact); `TestRestoreRefusesBrokenMergeSnapshots` drives every case |
| analytics/report | `regional_assemble.go:162:18` | CONDITIONALS_BOUNDARY `a.Region < b.Region` -> `<=` | equivalent: the last tie-break of `rowLess`, rows are unique per (bucket, network, region) |
| analytics/report | `regional_assemble.go:199:26` | CONDITIONALS_BOUNDARY `a.units <= 0` -> `< 0` | not investigated further (package above the gate; no production change in this PR) |
| analytics/report | `regional_assemble.go:159:15` | CONDITIONALS_NEGATION | LIVED on develop, KILLED on this branch with no change: whether a test sees the network-vs-region order depends on map iteration order; either outcome passes the gate |
| analytics/report | `regional_assemble.go:102:19` | NOT COVERED | tagless `switch` `case` artefact |

The switch-case NOT COVERED mutants could be removed only by an if-chain rewrite of production code, which this
test-only change does not make; every package passes with them.
