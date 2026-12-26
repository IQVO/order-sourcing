package kafka

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	ce "github.com/cloudevents/sdk-go/v2/event"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

const payloadSecret = "jane.doe@example.com"

// A payload that does not decode is never quoted by the error.
func TestDecodeErrorsDoNotQuoteThePayload(t *testing.T) {
	type data struct {
		Quantity int `json:"quantity"`
	}
	for name, body := range map[string]string{
		"wrong type": `{"quantity":"` + payloadSecret + `"}`,
		"number":     `{"quantity":123456.5}`,
	} {
		e := ce.New()
		if err := e.SetData(ce.ApplicationJSON, []byte(body)); err != nil {
			t.Fatal(err)
		}
		_, err := decodeData[data](e)
		if !errors.Is(err, errBadPayload) {
			t.Fatalf("%s: err = %v, want errBadPayload", name, err)
		}
		if strings.Contains(err.Error(), payloadSecret) || strings.Contains(err.Error(), "123456") {
			t.Errorf("%s: error quotes the payload: %v", name, err)
		}
	}
}

func TestInvalidEnvelopeIsLoggedWithoutItsContent(t *testing.T) {
	var logs bytes.Buffer
	c := &Consumer{Name: "c", Topic: "t", Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	msg := `{"specversion":"1.0","id":"1","source":"s","type":"x","time":"` + payloadSecret + `"}`

	if err := c.HandleMessage(context.Background(), []byte(msg)); err != nil {
		t.Fatal(err)
	}
	if logs.Len() == 0 || strings.Contains(logs.String(), payloadSecret) {
		t.Fatalf("log = %s", logs.String())
	}
}

// The consume loop logs and dead-letters under the failed attempt's span.
func TestFailureLogAndDeadLetterJoinTheConsumeSpan(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	previousTP, previousProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(previousTP); otel.SetTextMapPropagator(previousProp) })

	writer := &captureDLQ{}
	var logged []trace.SpanContext
	loop := consumeLoop{
		handle: func(ctx context.Context, msg kafkago.Message) error {
			return processTraced(ctx, "orders", msg, func(context.Context) error { return errPoison })
		},
		logger:      slog.New(spanRecordingHandler{seen: &logged}),
		maxAttempts: 1,
		deadLetter: func(ctx context.Context, msg kafkago.Message, cause error) error {
			return publishDeadLetter(ctx, writer, "orders.dlq", msg, cause)
		},
	}
	if err := loop.handleWithDeadLetter(context.Background(), RetryPolicy{}.withDefaults(), sleepCtx, kafkago.Message{Topic: "orders"}); err != nil {
		t.Fatal(err)
	}

	spans := rec.Ended()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want consume and publish", len(spans))
	}
	consume, publish := spans[0], spans[1]
	if publish.Name() != "orders.dlq publish" || publish.Parent().SpanID() != consume.SpanContext().SpanID() {
		t.Fatalf("publish %q parent %s, want child of %s", publish.Name(), publish.Parent().SpanID(), consume.SpanContext().SpanID())
	}
	if len(logged) != 1 || logged[0].SpanID() != consume.SpanContext().SpanID() {
		t.Fatalf("log span contexts = %v", logged)
	}
	var traceparents []string
	for _, h := range writer.msgs[0].Headers {
		if h.Key == "traceparent" {
			traceparents = append(traceparents, string(h.Value))
		}
	}
	if len(traceparents) != 1 || !strings.Contains(traceparents[0], publish.SpanContext().SpanID().String()) {
		t.Fatalf("traceparent headers = %v", traceparents)
	}
}

type captureDLQ struct{ msgs []kafkago.Message }

func (w *captureDLQ) WriteMessages(_ context.Context, msgs ...kafkago.Message) error {
	w.msgs = append(w.msgs, msgs...)
	return nil
}

func (w *captureDLQ) Close() error { return nil }

type spanRecordingHandler struct{ seen *[]trace.SpanContext }

func (h spanRecordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h spanRecordingHandler) Handle(ctx context.Context, _ slog.Record) error {
	*h.seen = append(*h.seen, trace.SpanContextFromContext(ctx))
	return nil
}

func (h spanRecordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h spanRecordingHandler) WithGroup(string) slog.Handler { return h }
