package producespan_test

import (
	"context"
	"errors"
	"testing"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/claudioed/order-sourcing/internal/adapters/kafka/producespan"
)

const stored = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func record(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	previousTP, previousProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(previousTP); otel.SetTextMapPropagator(previousProp) })
	return rec
}

func TestStartContinuesTheStoredTraceAndReplacesTheHeader(t *testing.T) {
	rec := record(t)
	in := []kafkago.Header{{Key: "traceparent", Value: []byte(stored)}}

	out, end := producespan.Start(context.Background(), "orders", in)
	end(errors.New("broker down"))

	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("spans = %d, want 1", len(spans))
	}
	s := spans[0]
	if s.Name() != "orders publish" || s.SpanKind() != trace.SpanKindProducer || s.Status().Code != codes.Error {
		t.Fatalf("span = %q %v %v", s.Name(), s.SpanKind(), s.Status())
	}
	if got := s.Parent().SpanID().String(); got != "b7ad6b7169203331" {
		t.Fatalf("parent = %s", got)
	}
	want := "00-" + s.SpanContext().TraceID().String() + "-" + s.SpanContext().SpanID().String() + "-01"
	if len(out) != 1 || string(out[0].Value) != want {
		t.Fatalf("headers = %v, want one traceparent %s", out, want)
	}
	if string(in[0].Value) != stored {
		t.Fatal("the input headers were modified")
	}
}

func TestStartPrefersTheSpanOfTheContext(t *testing.T) {
	rec := record(t)
	ctx, parent := otel.Tracer("test").Start(context.Background(), "parent")

	_, end := producespan.Start(ctx, "orders.dlq", []kafkago.Header{{Key: "traceparent", Value: []byte(stored)}})
	end(nil)
	parent.End()

	if got := rec.Ended()[0].Parent().SpanID(); got != parent.SpanContext().SpanID() {
		t.Fatalf("parent = %s, want the context span", got)
	}
}
