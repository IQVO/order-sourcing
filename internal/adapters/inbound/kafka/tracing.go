package kafka

import (
	"context"
	"errors"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/claudioed/order-sourcing/internal/application/errdesc"
)

// consumerTracerName is the instrumentation scope of the consumer spans.
const consumerTracerName = "order-sourcing/inbound/kafka"

// headerCarrier adapts a kafka-go header slice to propagation.TextMapCarrier
// for READING the W3C traceparent/tracestate the producer's outbox relay
// published, so the consumer span becomes a child of the span that enqueued the
// event. kafka-go has no OTel instrumentation of its own. It is read-only: Set
// is a no-op because a consumer never re-injects into the message it read.
type headerCarrier struct {
	headers []kafkago.Header
}

var _ propagation.TextMapCarrier = headerCarrier{}

// Get returns the value of the first header with the given key, or "".
func (c headerCarrier) Get(key string) string {
	for _, h := range c.headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

// Set is a no-op: see the type comment.
func (c headerCarrier) Set(string, string) {}

// Keys lists every header key present.
func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(c.headers))
	for _, h := range c.headers {
		keys = append(keys, h.Key)
	}
	return keys
}

// handleTraced runs one handling attempt of msg inside a consumer span named
// "<topic> process", parented to the trace carried in the message headers (a
// message without them starts a new trace). The ctx the handlers receive
// carries that span, so the use case's logs get its trace_id and any event the
// handler enqueues continues the same trace. A returned error marks the span.
func (c *Consumer) handleTraced(ctx context.Context, msg kafkago.Message) error {
	return processTraced(ctx, c.Topic, msg, func(ctx context.Context) error { return c.HandleMessage(ctx, msg.Value) })
}

// processTraced runs handle inside the consumer span of msg (see handleTraced);
// fallbackTopic names the span when the message carries no topic.
func processTraced(ctx context.Context, fallbackTopic string, msg kafkago.Message, handle func(ctx context.Context) error) error {
	topic := msg.Topic
	if topic == "" {
		topic = fallbackTopic
	}
	ctx = otel.GetTextMapPropagator().Extract(ctx, headerCarrier{headers: msg.Headers})
	ctx, span := otel.Tracer(consumerTracerName).Start(ctx, topic+" process",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			semconv.MessagingSystemKafka,
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationName("process"),
		),
	)
	defer span.End()

	err := handle(ctx)
	if err != nil {
		desc := errdesc.Safe(err)
		span.RecordError(errors.New(desc))
		span.SetStatus(codes.Error, desc)
		return &tracedError{err: err, span: span.SpanContext()}
	}
	return nil
}

// tracedError carries the consume span of a failed attempt to the consume loop,
// which logs and dead-letters outside that span. The text is the cause's.
type tracedError struct {
	err  error
	span trace.SpanContext
}

func (e *tracedError) Error() string { return e.err.Error() }

func (e *tracedError) Unwrap() error { return e.err }

// spanContextOf returns ctx carrying the consume span of err, when it has one.
func spanContextOf(ctx context.Context, err error) context.Context {
	var traced *tracedError
	if errors.As(err, &traced) && traced.span.IsValid() {
		return trace.ContextWithSpanContext(ctx, traced.span)
	}
	return ctx
}
