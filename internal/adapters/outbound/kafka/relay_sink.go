package kafka

import (
	"context"
	"fmt"
	"time"

	segmentio "github.com/segmentio/kafka-go"

	"github.com/claudioed/order-sourcing/internal/adapters/kafka/producespan"
	"github.com/claudioed/order-sourcing/internal/application/outbox"
)

// syncWriterBatchSize is 1 because the relay writes one row per WriteMessages
// call: a larger batch never fills, so each call would wait out BatchTimeout.
const syncWriterBatchSize = 1

// syncWriterBatchTimeout bounds how long an unfilled batch lingers. kafka-go's
// default is 1s; with a batch size of 1 no batch waits for it.
const syncWriterBatchTimeout = 10 * time.Millisecond

// syncWriterRequiredAcks makes every write wait for the broker's
// acknowledgement; kafka-go's default (RequireNone) would let the relay mark
// rows published that the broker never stored.
const syncWriterRequiredAcks = segmentio.RequireAll

// Writer is the subset of *segmentio.Writer RelaySink depends on, so unit
// tests can substitute a fake.
type Writer interface {
	WriteMessages(ctx context.Context, msgs ...segmentio.Message) error
}

// RelaySink writes already-encoded outbox messages to the topic each names.
// Its Writer has NO fixed Topic (kafka-go requires exactly one of
// Writer.Topic / Message.Topic). Settings follow the fleet's sync writer:
// RequireAll acks, BatchSize 1, the Hash balancer on the key (the
// plan id, so one plan's events stay ordered on one partition) and
// AllowAutoTopicCreation. Constructing it never dials.
type RelaySink struct {
	writer Writer
}

// NewRelaySink constructs a RelaySink over brokers. It does not dial.
func NewRelaySink(brokers []string) *RelaySink {
	return NewRelaySinkWithWriter(&segmentio.Writer{
		Addr:                   segmentio.TCP(brokers...),
		Balancer:               &segmentio.Hash{},
		BatchSize:              syncWriterBatchSize,
		BatchTimeout:           syncWriterBatchTimeout,
		RequiredAcks:           syncWriterRequiredAcks,
		AllowAutoTopicCreation: true,
	})
}

// NewRelaySinkWithWriter constructs a RelaySink over an explicit Writer (a
// fake in tests). The writer must NOT have a Topic set.
func NewRelaySinkWithWriter(w Writer) *RelaySink { return &RelaySink{writer: w} }

// Send writes msgs in one WriteMessages call, each under its own producer span
// parented to the trace stored with the outbox row.
func (s *RelaySink) Send(ctx context.Context, msgs ...outbox.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]segmentio.Message, len(msgs))
	ends := make([]func(error), 0, len(msgs))
	end := func(err error) {
		for _, e := range ends {
			e(err)
		}
	}
	for i, m := range msgs {
		if m.Topic == "" {
			err := fmt.Errorf("kafka relay sink: message %d (%s) has no topic", i, m.EventType)
			end(err)
			return err
		}
		headers := make([]segmentio.Header, len(m.Headers))
		for j, h := range m.Headers {
			headers[j] = segmentio.Header{Key: h.Key, Value: []byte(h.Value)}
		}
		headers, endSpan := producespan.Start(ctx, m.Topic, headers)
		ends = append(ends, endSpan)
		out[i] = segmentio.Message{Topic: m.Topic, Key: m.Key, Value: m.Value, Headers: headers}
	}
	err := s.writer.WriteMessages(ctx, out...)
	end(err)
	if err != nil {
		return fmt.Errorf("kafka relay sink: write %d message(s): %w", len(out), err)
	}
	return nil
}

// Close releases the underlying Kafka writer.
func (s *RelaySink) Close() error {
	if w, ok := s.writer.(*segmentio.Writer); ok {
		return w.Close()
	}
	return nil
}
