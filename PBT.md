# Property-based and fuzz tests

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md`. Run: `make prop` (rapid, 1000 checks), `make fuzz-smoke` (every `Fuzz*`, 10s each).

## Fuzz targets (Go native fuzzing)

| Target | Package | Contract |
|---|---|---|
| `FuzzDecodeStrictAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/a2a` | FuzzDecodeStrictAcceptsOnlyOneJSONValue: any bytes either decode or are rejected; an accepted document is one JSON value (trailing data, including a stray closing bracket, is never accepted), or empty (documented: an absent docume |
| `FuzzParseSkillRequestText` | `internal/adapters/inbound/a2a` | FuzzParseSkillRequestText: a text part holding any string never panics the request parser. An accepted request names a skill and came from one valid JSON document; a rejected one is a 400 malformed-request problem with an empty re |
| `FuzzFindAssignmentsSkill` | `internal/adapters/inbound/a2a` | FuzzFindAssignmentsSkill: the find_assignments skill answers exactly what the stored data and its documented argument rules say. A NUL in a filter is a 400, a limit outside 0..500 or an unknown state a 422, anything else the store |
| `FuzzAssignmentDetailSkill` | `internal/adapters/inbound/a2a` | FuzzAssignmentDetailSkill: assignment_detail returns exactly the stored assignment whose id was asked for; a blank id is a 400, a NUL in the id a 404, an unknown id a 404; never a 500. |
| `FuzzSkillRawArguments` | `internal/adapters/inbound/a2a` | FuzzSkillRawArguments: any argument bytes to either skill never panic and come back as a problem with a client status (400/404/422) or as a result, never a 500. |
| `FuzzListAssignmentsArguments` | `internal/adapters/inbound/mcp` | FuzzListAssignmentsArguments: list_assignments fails exactly when the state is unknown or the limit is outside 0..500 (validation-failed); otherwise it returns the stored assignments that match every given filter, in id order, cap |
| `FuzzGetAssignmentID` | `internal/adapters/inbound/mcp` | FuzzGetAssignmentID: get_assignment returns exactly the stored assignment whose id was asked for, and a not-found tool error for every other string; never a transport error and never a panic. |
| `FuzzToolCallRawArguments` | `internal/adapters/inbound/mcp` | FuzzToolCallRawArguments: any JSON arguments to any tool name never panic the server and never poison the session: a well-formed call afterwards still succeeds. |
| `FuzzDecodeOptionalJSONAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/http` | FuzzDecodeOptionalJSONAcceptsOnlyOneJSONValue: any request body either decodes or is rejected; an accepted body is exactly one JSON value (trailing data, including a stray closing bracket, is never accepted). |
| `FuzzListQueryString` | `internal/adapters/inbound/http` | FuzzListQueryString: any raw query string on GET /assignments is answered with a page or a problem, never a 5xx; a page never holds more items than the fake returned and carries no cursor when the whole result fits the asked limit |
| `FuzzReoptimiseRequest` | `internal/adapters/inbound/http` | FuzzReoptimiseRequest: any id and body to POST /assignments/{id}/reoptimisations is answered with the reoptimised assignment or a problem, never a 5xx. It reaches the use case exactly when the body is empty or one JSON object hold |
| `FuzzContainsNULAgreesWithJSONStrings` | `internal/adapters/inbound/http` | FuzzContainsNULAgreesWithJSONStrings: containsNUL never panics on any bytes, and for a JSON string it agrees with the string itself (raw NUL byte or the \u0000 escape found; an escaped backslash followed by "u0000" is not a NUL). |
| `FuzzDecodeCursor` | `internal/adapters/inbound/http/page` | FuzzDecodeCursor: any string is either rejected with ErrInvalidCursor or decodes to a position with a non-empty id that re-encodes to a cursor decoding to the same position. |
| `FuzzLimitAndCursorQuery` | `internal/adapters/inbound/http/page` | FuzzLimitAndCursorQuery: any raw query string never panics the query readers, and Limit only ever returns a value inside 1..MaxLimit. |
| `FuzzConsumersHandleEventData` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleEventData: a well-formed CloudEvents 1.0 envelope around ANY data payload never panics a consumer and never makes it return an error: deterministic problems are acknowledged, or (with a dead-letter writer) retur |
| `FuzzConsumersHandleRawMessage` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleRawMessage: any bytes at all on a topic never panic a consumer and never make it return an error (a message that is not a CloudEvent is logged and skipped). |
| `FuzzReportsQueryString` | `internal/adapters/inbound/reportshttp` | FuzzReportsQueryString: any query string on any report route is answered with the report (200) or a 400 problem naming the bad parameter; never a 5xx while the reader works. An answered range report asked the reader for a range of |
| `FuzzParseRange` | `internal/analytics/report` | FuzzParseRange: any from/to text and any clock never panic; a rejection is one of the documented parameter errors; an accepted range starts and ends on a UTC midnight, spans 1..MaxDays days, and echoes back every bound that was gi |

## Properties (pgregory.net/rapid)

| Test | Package | Property |
|---|---|---|
| `TestCursorRoundTripProp` | `internal/adapters/inbound/http/page` | TestCursorRoundTripProp: Decode(Encode(p)) == p for every position with a non-empty id. |
| `TestPagesConcatenateToTheFullListProp` | `internal/adapters/inbound/http/page` | TestPagesConcatenateToTheFullListProp: walking a keyset-ordered collection page by page returns every row once, in order, never more than `limit` per page, and ends on a page without a cursor. |
| `TestLimitProp` | `internal/adapters/inbound/http/page` | TestLimitProp: Limit accepts exactly the integers 1..MaxLimit and rejects everything else. |
| `TestProfileAndStatusAreOrderIndependentProp` | `internal/domain/network` | TestProfileAndStatusAreOrderIndependentProp: the read models are fed by independent topics that arrive in any order (ADR 0003): applying the same node profile revisions, or the same ACTIVE/SUSPENDED status events with distinct ins |
| `TestRetiredIsFinalProp` | `internal/domain/network` | TestRetiredIsFinalProp: once a node is RETIRED no later status event moves it, and nothing but a newer instant moves an earlier status. |
| `TestScheduleAndCapacityCommuteProp` | `internal/domain/network` | TestScheduleAndCapacityCommuteProp: a departure's or wave's schedule and capacity events arrive in any order and end in the same remaining capacity; a cancelled row stays cancelled when its schedule arrives; a wave's declared cost |
| `TestAssignmentLifecycleProp` | `internal/domain/assignment` | Model-based (explicit 5-80 step loop, see "Model-based coverage"): all 18 commands of the FulfillmentAssignment aggregate, merge (carrier and follower) and vendor cancel answers included, with legal and illegal payloads; every verdict (error class via `errors.Is`, no-op, landing state, one version bump), every emitted event (name, nodes, reason, release number, member count, promised latest delivery) and every getter-level fact (candidate, releases and their nodes, exclusions, merge links, cancel request, tracking) is compared with an independent model; refused commands change nothing; `Restore(Snapshot())` round-trips after every step. |
| `TestAssignmentLifecyclePropCoverage` | `internal/domain/assignment` | Generator coverage of the model above: over 3 x 100 default checks every command ran AND was accepted at least once, and every state, a merged carrier and follower in RELEASED and LOCKED, and a pending cancel request were reached. |
| `TestAssignmentServiceModelProp` | `internal/application/usecases` | Model-based test of the use cases (QueueAssignment, ReleaseToNode, HandleNodeRefusal, LockAssignment, MarkShipped, MarkDelivered, CancelAssignment, Queries) over the in-memory store: answers, error classes, stored state/version/node/exclusions/releases/tracking, list and get match the model; a replayed CloudEvents id (inbox) answers nothing, changes nothing and publishes nothing; every outbox event, encoded by the real encoder and decoded as CloudEvents 1.0, has the model's name, subject, `type`, `source` and topic. |
| `TestAssignmentServiceModelPropCoverage` | `internal/application/usecases` | Generator coverage of the service model: every action ran and every non-initial state was reached at 100 default checks. |
| `TestDeclarationsLatestInstantWinsProp` | `internal/domain/network` | Replay: lane and wave cost/emission declarations and listing availability end on the value of the latest instant in any arrival order (reference oracle: a plain scan), the stored/ignored flag of every apply is the model's, and a replay of the latest declaration changes nothing. |
| `TestStaticFactsKeepEarlierDeclarationsProp` | `internal/domain/network` | LaneOpened / DeliveryWaveScheduled before or after the declarations (and the close) end in the same row, holding the opened facts and every declaration. |
| `TestNewerRowsProp` | `internal/domain/network` | ServiceArea replaces a stored row exactly on a higher version; a Scorecard exactly when computed no earlier. |
| `TestValidIDProp` | `internal/domain/shared` | TestValidIDProp: ValidID accepts exactly the strings of 1..64 bytes from A-Z a-z 0-9 . _ : - that start with a letter or a digit (the documented shape), whatever bytes it is given. |
| `TestValidTextNProp` | `internal/domain/shared` | TestValidTextNProp: a text built from printable runes, with no space at either end and within the limit is accepted; each way of breaking one rule (empty, blank edge, one rune too long, control character) is refused. |
| `TestUTCProp` | `internal/domain/shared` | TestUTCProp: UTC keeps the instant, is idempotent and puts every non-zero time in UTC; the zero time stays zero. |
| `TestSearchOptionsAreSoundProp` | `internal/domain/sourcing` | TestSearchOptionsAreSoundProp: every option the search returns is acceptable to the aggregate (Queue takes it as a candidate for a group with that very promise), reaches a usable wave of the destination's station inside the promis |
| `TestSearchOrderingProp` | `internal/domain/sourcing` | TestSearchOrderingProp: under the default policy the options come best first by the documented comparator, each (node, pickup departure) pair appears once, and Best is the first option (or none when the set is empty). With a budge |
| `TestSearchIsIndependentOfInputOrderProp` | `internal/domain/sourcing` | TestSearchIsIndependentOfInputOrderProp: the result is a function of the content of the world, never of the order its departures, waves, listings and pressure rows were stored in. |
| `TestSearchExclusionAndDeadlineProp` | `internal/domain/sourcing` | TestSearchExclusionAndDeadlineProp: excluding more nodes removes exactly their options and reorders nothing else (default policy); a later deadline never loses an option; a cross-region surcharge changes only the surcharge of cros |
| `TestOwnerChoiceProp` | `internal/domain/sourcing` | TestOwnerChoiceProp: the pick is a listing that covers the line in full; the operator's own stock wins whenever it covers; otherwise the covering seller with the most stock, ties to the lowest owner reference; no listing is picked |
| `TestPublishProp` | `internal/domain/policy` | TestPublishProp: Publish accepts exactly the documents whose three levers are inside their documented ranges (a refusal is a validation error and creates nothing), gives the next version of a valid current one (and refuses a curre |
| `TestRestoreRefusesWhatPublishCouldNotMakeProp` | `internal/domain/policy` | TestRestoreRefusesWhatPublishCouldNotMakeProp: Restore accepts exactly the snapshots Publish could have produced (levers in range, version in 1..MaxVersion, publishedAt set); everything else is a corrupt row. |
| `TestParseRangeDefaultsAndLimitsProp` | `internal/analytics/report` | TestParseRangeDefaultsAndLimitsProp: with valid days the range is accepted exactly when from <= to and it spans at most MaxDays days; an omitted bound gives a range DefaultDays long ending on `to` (or today). |

## Model-based coverage

Classes follow the fleet rule (A stateful aggregate -> model-based test; B pure policy -> Hughes properties; C read model -> replay properties; D untrusted decoder -> fuzz; E nothing to test).

| Package | Class | What covers it |
|---|---|---|
| `internal/domain/assignment` | A (FulfillmentAssignment, 18 command methods, Snapshot/Restore) | `TestAssignmentLifecycleProp` + `...Coverage` (upgraded, below) |
| `internal/domain/network` | C (read-model rows merged from sibling events, ADR 0003) | wave-1 order-independence properties + `TestDeclarationsLatestInstantWinsProp`, `TestStaticFactsKeepEarlierDeclarationsProp`, `TestNewerRowsProp` (new) |
| `internal/domain/policy` | B (`Publish` is a pure next-version function, `Restore` its inverse; no command method mutates a policy) | wave-1 `TestPublishProp`, `TestRestoreRefusesWhatPublishCouldNotMakeProp` |
| `internal/domain/shared` | B (id/text validators, UTC, event header) | wave-1 `TestValidIDProp`, `TestValidTextNProp`, `TestUTCProp` |
| `internal/domain/sourcing` | B (pure candidate search, ranking, owner choice, merge) | wave-1 search/ordering/order-independence/exclusion/owner properties; Merge boundary examples (`merge_bounds_test.go`, new) |
| `internal/application/usecases` | application service | `TestAssignmentServiceModelProp` + `...Coverage` (new) |
| `internal/analytics/report` | B (range rules, KPI assembly) | wave-1 `TestParseRangeDefaultsAndLimitsProp`, `FuzzParseRange` |

Decoders (class D) are the fuzz targets in the table at the top (A2A, MCP, REST, cursor, Kafka consumers, reports).

Upgrade of the wave-1 aggregate model (`lifecycle_prop_test.go` replaced by `lifecycle_model_{prop,cmds,merge}_test.go`):
- Commands added: `ReleaseConsolidated`, `ReleaseAsFollower`, `LockFollower`, `Requeue`, `GrantRequestedCancel`, `DenyRequestedCancel` (the group draws a consolidationKey half the time; followers are drawn in any order, with refusable shapes: none, the carrier itself, a duplicate, a bad id, MaxLines + 1 lines, and the accepted MaxLines boundary). The merge guards of the existing commands (`Cancel`/`RequestCancel` refuse a live merge member with `ErrCancelWhileMerged`, `RefuseCancel` answers it, `Lock` refuses a follower, a refused carrier raises `AssignmentsDeconsolidated`) are in the model.
- Event postconditions: every accepted command's events are compared with the model's list (name plus the fields the model knows), not only their count and version stamp.
- The model no longer reads the aggregate: the cancel request's instant and reason are the model's own (wave 1 read `CancelRequest().RequestedAt` back).
- Invariants extended: release nodes, tracking numbers, delivered count, merge links, cancel request, pickup departure after LOCKED.
- Generator coverage (`TestAssignmentLifecyclePropCoverage`), with an "accepted at least once" counter per command.
- Shape: an explicit loop of 5-80 steps (not `t.Repeat`) over a menu where "advance" (the next happy-path command with valid payloads, including the vendor's answers and the merge commands) takes half of the draws: with 18 commands a uniform `t.Repeat` reached DELIVERED, a merged lock or the vendor's answers to a pending cancel request in too few runs at rapid's default 100 checks. The coverage test runs three rounds of 100 checks because the cancel answers sit four commands deep (0 misses in 300 repetitions).

Every new property was checked against hand mutations (`go test -overlay`, worktree untouched): 12 aggregate mutations (merge guards of Cancel/RequestCancel/Lock/LockFollower/ReleaseAsFollower, the carrier's withdrawal and deconsolidation events, DenyRequestedCancel's refusal, the revision reason and exclusion reset, Requeue's link reset, the stale-cancel cutoff), 6 network mutations and 5 service mutations (inbox claim, CancelRefused after the lock, the refused node's exclusion in the re-search, the analytics topic) all fail and shrink.

## Not covered, and why

- Merge across several aggregates (`sourcing.Merge`, the use cases' merged release, lock, dissolution): `TestAssignmentLifecycleProp` models the merge commands on one aggregate (as carrier or as follower), and the service model uses unmerged NEXT_DAY groups. `sourcing.Merge` keeps its example tests (`consolidate_test.go`, `merge_bounds_test.go`) and the use-case merge its example and BDD tests.
- The service model runs with `CancelHandshake` off (immediate cancel); the handshake (request, vendor answers, sweep) is modelled on the aggregate and keeps its use-case example tests. ReoptimiseAssignment, ApplyRevisedPromise, RecordPickupMoved and the projector are not in the service model (example tests, and the projector's read-model rules are the `network` properties).
- `TestAssignmentLifecycleProp` draws a repeated tracking number and expects `ErrValidation` (Findings). `LockFollower`'s repeat check (`if ok && last.Outcome == OutcomeAccepted`) cannot be told from `if ok` in any reachable state: a committed follower's last release is always the accepted one.
- The domain consumers run against the in-memory store and the real use cases with a never-failing dead-letter writer: retry behaviour on a transient repository failure, the inbox claim rollback and a failing DLQ write stay with the existing example tests. The analytics consumer runs against an always-accepting projection fake, so `report.ErrRejected` dead-lettering and transient `Apply` errors stay with `analytics_consumer_test.go`.
- Postgres-backed behaviour (repositories, outbox relay, idempotency table, projector, SQL report queries): integration tests (testcontainers) cover it. The in-memory store stands in for the repositories in the A2A, MCP and consumer targets.
- `cmd/*` composition roots and the `outbound/kafka` encoders (golden-file tests cover the envelopes).

## Findings

- Three JSON readers (`decodeStrict` in the A2A adapter, `decodeOptionalJSON` in `http/response.go`, and the body reader in `http/policy.go`) accepted a stray closing bracket (`{}}`): `dec.More()` is false before `}`/`]`. Fixed (the second token must be EOF); regression seeds are in the `Fuzz...Decode...` targets.

- The mutation gate was dead: `.gremlins.yaml` quoted both thresholds (`"95"`, `"90"`), which gremlins v0.6.0 reads as 0. Unquoted (same values); on develop `internal/domain/sourcing` sat at exactly 95.00% efficacy, which the live gate refuses (`<=`). Two Merge boundary tests (`merge_bounds_test.go`) kill the two killable survivors; MUTATION.md has the numbers. No production code changed.
- The model-based tests found no defect in the aggregate or the use cases: every disagreement during development was in the model and is fixed there.

- `MarkShipped` accepted a repeated tracking number (`["t1","t1"]`); `MarkDelivered` remembers each number once, so the shipment stayed SHIPPED forever and `FulfillmentDelivered` was never raised (ADR 0002 A8). Fixed in the decisions PR (branch `fix/order-sourcing-decisions`): a repeated number is `ErrValidation`. `TestMarkShippedRefusesARepeatedTrackingNumber` and the `repeat` draw of `TestAssignmentLifecycleProp` pin it. `Restore` is not tightened (rows already stored are read as before).
- `ApplyStatus` ended differently for ACTIVE@9 then RETIRED@5 (ACTIVE) and RETIRED@5 then ACTIVE@9 (RETIRED). Fixed in the same PR: ADR 0003 says RETIRED is final, so a RETIRED event wins over any other status whatever its instant, and of two RETIRED events the earliest instant is kept; every arrival order ends on the same row. `TestRetiredIsOrderIndependentProp` draws ACTIVE/SUSPENDED/RETIRED.
- MCP tools did not refuse a NUL (U+0000) in `state`, `nodeId`, `orderId` or `assignmentId`, so the Postgres repository could fail with SQLSTATE 22021 and the tool answered `internal-error`. Fixed in the same PR: a NUL in a filter is `validation-failed` (REST answers 400 there; the tools have no 400) and a NUL in `assignmentId` is `not-found` (REST 404 in the path, as A2A). `FuzzListAssignmentsArguments` and `FuzzGetAssignmentID` no longer skip NUL.

## Observations (behaviour left unchanged, for the owner)

- `Assignment.Reoptimise` on a QUEUED assignment with the SAME node but a different cost or release point saves the change and bumps `assignmentVersion` but raises no event (only a node change raises `FulfillmentReassigned`; "nothing changed" bumps nothing). The persisted version therefore moves without a matching event, so a consumer that expects every version in an event stream sees a gap. The property pins the current behaviour (`silent` change) and states it in a comment.
- Kafka consumers: with never-failing fakes every outcome is nil, or (with a dead-letter writer wired) the poison marker that makes the run loop dead-letter at once. Any other error is retried by the loop by design; none was produced by the fuzzers. The never-applicable aggregate errors (`ErrNotFound`, illegal transition, locked, release not pending, stale revision/version) are acknowledged, not retried.

- cloudevents.Decode tolerates member order and numbers beyond float64 inside `data` (harness-template decision 0003): the SDK failed the envelope, dropped the members after `data` or cut `data` short, so a valid event was rejected as not-a-CloudEvent. `cloudevents_order_test.go` pins it.
