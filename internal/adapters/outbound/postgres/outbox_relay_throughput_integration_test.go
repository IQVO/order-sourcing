//go:build integration

package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/claudioed/order-sourcing/internal/adapters/outbound/kafka"
	outboxrelay "github.com/claudioed/order-sourcing/internal/adapters/outbound/outbox"
	"github.com/claudioed/order-sourcing/internal/adapters/outbound/postgres"
	"github.com/claudioed/order-sourcing/internal/testing/kafkatest"
	"github.com/claudioed/order-sourcing/internal/testing/pgtest"
)

// The relay sends one message per WriteMessages call (that is what keeps the
// stop-at-first-failure order), so the production writer must not linger on a
// batch that will never fill.
func TestRelayDrainsABacklogThroughTheProductionSink(t *testing.T) {
	const rows = 50
	ctx := context.Background()
	pool := pgtest.NewPool(t)
	ob := postgres.NewOutbox(pool, kafka.Encoder{})
	topic := kafkatest.Topic(t, "relay-throughput")
	names := make([]string, rows)
	for i := range names {
		names[i] = "delivered"
	}
	appendEvents(t, ob, names...)
	if _, err := pool.Exec(ctx, `UPDATE outbox_events SET topic = $1`, topic); err != nil {
		t.Fatal(err)
	}
	sink := kafka.NewRelaySink(kafkatest.Brokers(t))
	t.Cleanup(func() { _ = sink.Close() })
	relay := outboxrelay.NewOutboxRelay(ob, sink, nil)

	start := time.Now()
	n, err := relay.RelayOnce(ctx)
	took := time.Since(start)

	if err != nil || n != rows {
		t.Fatalf("published %d of %d: %v", n, rows, err)
	}
	t.Logf("published %d rows in %s (%.1f events/s)", n, took, float64(n)/took.Seconds())
	if took > 10*time.Second {
		t.Fatalf("draining %d rows took %s, want under 10s", rows, took)
	}
	kafkatest.ReadN(t, topic, rows, 30*time.Second)
}
