// Package producespan is the producer span of every message this service
// publishes: the outbox relay's and the dead-letter writers'.
package producespan

import (
	"context"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "order-sourcing/kafka/producer"

// Start opens the "<topic> publish" producer span of one message and returns
// the headers to send, a copy of headers whose trace context is the span's, and
// the func that ends the span with the write's outcome. The parent is the span
// in ctx, or, without one, the trace context already carried by headers. With
// no tracer provider installed the headers come back with the same values.
func Start(ctx context.Context, topic string, headers []kafkago.Header) ([]kafkago.Header, func(error)) {
	out := append([]kafkago.Header(nil), headers...)
	carrier := headerCarrier{headers: &out}
	propagator := otel.GetTextMapPropagator()
	if !trace.SpanContextFromContext(ctx).IsValid() {
		ctx = propagator.Extract(ctx, carrier)
	}
	ctx, span := otel.Tracer(tracerName).Start(ctx, topic+" publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			semconv.MessagingSystemKafka,
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationName("publish"),
		),
	)
	propagator.Inject(ctx, carrier)
	return out, func(err error) {
		if err != nil {
			// The writer's error names brokers and topics, never the payload.
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}
}

// headerCarrier adapts a kafka-go header slice to propagation.TextMapCarrier.
type headerCarrier struct{ headers *[]kafkago.Header }

// Get returns the value of the first header with the given key, or "".
func (c headerCarrier) Get(key string) string {
	for _, h := range *c.headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

// Set replaces the first header with the given key, or appends one.
func (c headerCarrier) Set(key, value string) {
	for i := range *c.headers {
		if (*c.headers)[i].Key == key {
			(*c.headers)[i].Value = []byte(value)
			return
		}
	}
	*c.headers = append(*c.headers, kafkago.Header{Key: key, Value: []byte(value)})
}

// Keys lists every header key present.
func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(*c.headers))
	for _, h := range *c.headers {
		keys = append(keys, h.Key)
	}
	return keys
}
