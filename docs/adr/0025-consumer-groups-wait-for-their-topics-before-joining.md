# ADR 0025: Consumer groups wait for their topics before joining

## Status

Accepted (2026-12-15). Additive: no contract, schema, environment variable or
readiness change. Applies the fleet fix first made in inbound-receiving (its
ADR 0028) to every consumer-group reader of this repository.

## Context

This service runs two kinds of group consumer, and both call
`kafkago.NewReader` at construction:

| Site | Binary | Topics | Group |
| --- | --- | --- | --- |
| `NewConsumer` (`Consumer`, one per entry of `Handlers.Topics()`: nine at boot) | `cmd/api` | one sibling topic each | one env-supplied group per consumer |
| `NewAnalyticsConsumer` (`AnalyticsConsumer`, ADR 0013) | `cmd/os-projector` | **two**: `retailnetwork.order-sourcing.events` and `...analytics` (`GroupTopics`) | `OS_PROJECTOR_GROUP` |

A consumed sibling topic does not exist on a fresh cluster until its producer
has written once (the broker auto-creates topics on first write; this service
never creates one), and the projector's own two topics do not exist until
`cmd/api`'s relay has written to them. On kafka-go v0.4.51 a group that joins
before its topic exists is unrecoverable without a restart:

- `kafkago.NewReader` starts the consumer group join at **construction**, not at
  the first fetch.
- kafka-go's group leader tolerates a missing topic and returns a generation
  with **empty assignments**.
- `WatchPartitionChanges` is off (the default, and this repository's readers),
  so nothing triggers the rebalance when the topic later appears: the heartbeat
  keeps the empty generation alive and the reader stays silent.

The runbook said "its consumer retries with only logs"; there is no retry in
that path, which is why this ADR corrects it. The `kafka.go` comment that the
reader "does not dial the broker" was true of the TCP connection only.

Red-first evidence (`internal/adapters/inbound/kafka/topic_wait_integration_test.go`,
testcontainers Kafka `confluentinc/confluent-local:7.6.1` with
`auto.create.topics.enable=false`, group coordinator bootstrapped first; each
test starts the real consumer before its topic(s) exist, creates them ~3 s
later and publishes one valid CloudEvent per topic). On unmodified `develop`
both fail after the 60 s helper timeout:

- `TestConsumerPicksUpTopicCreatedAfterStart`: `timed out after 60s waiting for: the consumer picked the topic up after it appeared`
- `TestAnalyticsConsumerWaitsForBothTopicsBeforeJoining`: `timed out after 60s waiting for: the projector consumed from BOTH topics once both existed`

With the wait both pass.

Two near-misses hide the defect on other setups, and the tests are built around
them: on a broker with `auto.create.topics.enable=true` the consumer's own
metadata round trips create the topic, so the missing-topic window never exists
(the shared `kafkatest` broker auto-creates, so these tests start their own);
and on a fresh cluster the FIRST group join fails for several seconds with
`[15] Group Coordinator Not Available` while the internal offsets topic
bootstraps, so a topic appearing inside that window beats the first successful
join. The tests bootstrap the coordinator with a throwaway group first.

## Decision

1. `Consumer.Run` and `AnalyticsConsumer.Run` wait (`topicWait`) until every
   topic the consumer reads exists with a leader, polling the broker metadata,
   and only then build their reader (`lazyReader`): the join starts inside
   `kafkago.NewReader`, so the reader must not exist before the wait ends. The
   constructors no longer build the reader; `Run` does, exactly once, and
   `Close` before `Run` releases only the dead-letter writer. A `Reader`
   injected on the struct (unit-test fakes) is used as-is.
2. **A consumer that reads several topics waits for all of them.** The
   projector's single group member subscribes to two topics through one reader,
   so it waits for both `...events` and `...analytics` before joining: a join
   with either missing would leave the late topic unassigned for good.
3. Wait semantics: capped exponential backoff (250 ms doubling to 5 s), **no
   upper bound**, one INFO log per ~10 s naming the missing topics (`consumed
   topics do not exist yet; the consumer group has not joined`), and a
   cancelled context returns the context error (`cmd/api` and `cmd/os-projector`
   already treat `context.Canceled` as a clean stop). A probe error (broker down
   at boot) is retried exactly like a missing topic.
4. The probe never creates a topic. Each poll uses a FRESH `kafkago.Transport`
   (a shared transport serves metadata from its cached layout and would keep
   answering "does not exist" after the topic appeared); the transport's own
   discovery request asks for all topics and never names, or auto-creates, a
   missing one.
5. Topics stay OUT of `/readyz`. The wait sits in the consumer start path only.

## Consequences

- A fresh cluster converges without a pod restart: the sibling's first write
  creates the topic, the wait ends, the group joins, the events flow.
- A Kafka outage at boot no longer fails the consumer with a dial error: the
  wait retries (logging at most every ~10 s). A broker going away AFTER a
  successful join is unchanged: the reader error still returns from `Run`.
- Group-less readers are not sites and are untouched: the partition reader of
  `internal/testing/kafkatest` (`ReadN`, no `GroupID`). The dead-letter writers
  keep `AllowAutoTopicCreation`.
- No older ADR recorded this limit, so the index carries no status note; the
  row for this ADR is the record.
- The wait is a local copy (no shared module across repositories), as in the
  other fleet repositories that adopt it.

## Out of scope

- A `/readyz` change (readiness checks the broker, not the topics).
- kafka-go's `WatchPartitionChanges` as the alternative: a broader behavioural
  change than waiting once at startup, not verified against this defect.
- Topic creation by the service.
