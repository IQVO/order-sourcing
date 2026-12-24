//go:build integration

package kafka

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ce "github.com/cloudevents/sdk-go/v2/event"
	kafkago "github.com/segmentio/kafka-go"
	"github.com/testcontainers/testcontainers-go"
	tckafka "github.com/testcontainers/testcontainers-go/modules/kafka"

	"github.com/claudioed/order-sourcing/internal/adapters/kafka/cloudevents"
)

// ADR 0025: a consumer group that joins while a consumed topic does not exist
// yet must pick the topic up once it appears, without a restart. Each consumer
// starts BEFORE its topic(s) exist; the topics (and one valid event each)
// appear afterwards; the consumer must process them.
//
// The broker here has topic auto-creation DISABLED and the group coordinator
// is bootstrapped BEFORE any consumer starts. Both matter:
//
//   - A broker that auto-creates topics creates the topic from the consumer's
//     own metadata round trips, so the missing-topic window never exists
//     (the shared kafkatest broker auto-creates, so it is NOT used here).
//   - On a fresh cluster the FIRST group join fails for several seconds with
//     Group Coordinator Not Available (the internal offsets topic is still
//     bootstrapping); a topic appearing inside that window beats the first
//     successful join and masks the defect. A throwaway group bootstraps the
//     coordinator first, so the consumer's join succeeds immediately while its
//     topic is still missing: kafka-go's leader then assigns no partitions
//     and, with WatchPartitionChanges off (this repo's readers), nothing ever
//     triggers the rebalance when the topic appears.

var (
	noAutoCreateOnce    sync.Once
	noAutoCreateBrokers []string
	errNoAutoCreate     error
)

// startKafkaNoAutoCreate starts this file's dedicated Kafka container with
// auto.create.topics.enable=false and bootstraps its group coordinator.
func startKafkaNoAutoCreate(t *testing.T) []string {
	t.Helper()
	noAutoCreateOnce.Do(func() {
		ctx := context.Background()
		container, err := tckafka.Run(ctx, "confluentinc/confluent-local:7.6.1",
			tckafka.WithClusterID("order-sourcing-topic-wait-itest"),
			testcontainers.WithEnv(map[string]string{"KAFKA_AUTO_CREATE_TOPICS_ENABLE": "false"}),
		)
		if err != nil {
			errNoAutoCreate = err
			return
		}
		// Torn down with the test binary's container reaper (ryuk).
		noAutoCreateBrokers, errNoAutoCreate = container.Brokers(ctx)
		if errNoAutoCreate == nil {
			errNoAutoCreate = bootstrapGroupCoordinator(noAutoCreateBrokers)
		}
	})
	if errNoAutoCreate != nil {
		t.Fatalf("start no-auto-create kafka container: %v", errNoAutoCreate)
	}
	return noAutoCreateBrokers
}

// bootstrapGroupCoordinator joins a throwaway group on a throwaway topic and
// commits one offset, so the cluster's group coordinator (the internal
// offsets topic) is fully up before a consumer under test starts.
func bootstrapGroupCoordinator(brokers []string) error {
	topic := fmt.Sprintf("bootstrap.itest-%d", time.Now().UnixNano())
	if err := createTopic(brokers, topic); err != nil {
		return err
	}
	if err := publish(brokers, topic, []byte("boot"), []byte("bootstrap")); err != nil {
		return err
	}
	r := kafkago.NewReader(kafkago.ReaderConfig{Brokers: brokers, Topic: topic, GroupID: "bootstrap-" + topic})
	defer func() { _ = r.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	m, err := r.FetchMessage(ctx)
	if err != nil {
		return fmt.Errorf("bootstrap reader: %w", err)
	}
	return r.CommitMessages(ctx, m)
}

// createTopic creates a one-partition topic and waits for its leader.
func createTopic(brokers []string, topic string) error {
	conn, err := kafkago.Dial("tcp", brokers[0])
	if err != nil {
		return fmt.Errorf("dial broker: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.CreateTopics(kafkago.TopicConfig{Topic: topic, NumPartitions: 1, ReplicationFactor: 1}); err != nil {
		return fmt.Errorf("create topic %s: %w", topic, err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if parts, err := conn.ReadPartitions(topic); err == nil && len(parts) == 1 && parts[0].Leader.ID != 0 {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("topic %s never got a leader", topic)
}

// publish writes one message, retrying while the just-created topic is still
// unknown to the broker that serves the produce request.
func publish(brokers []string, topic string, key, value []byte) error {
	w := &kafkago.Writer{Addr: kafkago.TCP(brokers...), Topic: topic, RequiredAcks: kafkago.RequireAll,
		BatchTimeout: 10 * time.Millisecond, Transport: &kafkago.Transport{}}
	defer func() { _ = w.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var err error
	for attempt := 0; attempt < 50; attempt++ {
		if err = w.WriteMessages(ctx, kafkago.Message{Key: key, Value: value}); err == nil || !errors.Is(err, kafkago.UnknownTopicOrPartition) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

func mustCreateAndPublish(t *testing.T, brokers []string, topic string, value []byte) {
	t.Helper()
	if err := createTopic(brokers, topic); err != nil {
		t.Fatal(err)
	}
	if err := publish(brokers, topic, []byte("k"), value); err != nil {
		t.Fatalf("publish to %s: %v", topic, err)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out after 60s waiting for: %s", what)
}

type runnable interface {
	Run(ctx context.Context) error
	Close() error
}

// runUntilCleanup runs the consumer in the background for the test's life.
func runUntilCleanup(t *testing.T, c runnable) {
	t.Helper()
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(done); _ = c.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done; _ = c.Close() })
}

// TestConsumerPicksUpTopicCreatedAfterStart is the red-first evidence for the
// topic-existence wait on the domain consumer (cmd/api: one Consumer per
// consumed topic): it started against a missing topic and stayed silent.
func TestConsumerPicksUpTopicCreatedAfterStart(t *testing.T) {
	brokers := startKafkaNoAutoCreate(t)
	stamp := time.Now().UnixNano()
	topic := fmt.Sprintf("retailnetwork.order-sourcing.late-itest-%d", stamp)
	group := fmt.Sprintf("order-sourcing-late-itest-%d", stamp)
	evtType := cloudevents.Type("assignment", "TopicWaitProbe")
	var handled atomic.Int32
	handlers := map[string]HandlerFunc{evtType: func(context.Context, ce.Event) error { handled.Add(1); return nil }}

	runUntilCleanup(t, NewConsumer("late", brokers, topic, group, handlers, quietLogger()))

	// Leave the consumer alone against the missing topic for a while: the
	// group join succeeds (the coordinator is up) and assigns nothing.
	time.Sleep(3 * time.Second)

	mustCreateAndPublish(t, brokers, topic, probeEvent(t, "evt-late-1", cloudevents.StreamEvents))
	eventually(t, "the consumer picked the topic up after it appeared", func() bool { return handled.Load() == 1 })
}

// TestAnalyticsConsumerWaitsForBothTopicsBeforeJoining covers the projector's
// consumer, one group member subscribed to TWO topics: both are missing at
// start and appear 2 s apart. Waiting only for the first would build the
// reader against a missing second topic, which would then never be read.
func TestAnalyticsConsumerWaitsForBothTopicsBeforeJoining(t *testing.T) {
	brokers := startKafkaNoAutoCreate(t)
	stamp := time.Now().UnixNano()
	first := fmt.Sprintf("retailnetwork.order-sourcing.events.late-itest-%d", stamp)
	second := fmt.Sprintf("retailnetwork.order-sourcing.analytics.late-itest-%d", stamp)
	group := fmt.Sprintf("order-sourcing-analytics-late-itest-%d", stamp)
	projection := &fakeProjection{}

	c := NewAnalyticsConsumer(brokers, []string{first, second}, second+".dlq", group, projection, quietLogger())
	runUntilCleanup(t, c)

	time.Sleep(3 * time.Second)
	mustCreateAndPublish(t, brokers, first, ownEvent(t, "FulfillmentSourcingDecided", cloudevents.StreamEvents, "asg-1", decisionData()))
	time.Sleep(2 * time.Second)
	mustCreateAndPublish(t, brokers, second, ownEvent(t, "FulfillmentSourcingDecided", cloudevents.StreamAnalytics, "asg-1", decisionData()))

	eventually(t, "the projector consumed from BOTH topics once both existed", func() bool { return projection.applied() == 2 })
}

func probeEvent(t *testing.T, id, stream string) []byte {
	t.Helper()
	b, err := cloudevents.New(cloudevents.Spec{ID: id, Entity: "assignment", EventName: "TopicWaitProbe", Subject: "asg-1",
		Time: time.Now(), Stream: stream, Version: 1, Data: map[string]any{"assignmentId": "asg-1"}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
