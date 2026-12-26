package kafka

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"
)

type redactDLQ struct{ msg kafkago.Message }

func (d *redactDLQ) WriteMessages(_ context.Context, msgs ...kafkago.Message) error {
	d.msg = msgs[0]
	return nil
}

func (d *redactDLQ) Close() error { return nil }

func TestConsumeFailureTelemetryCarriesNoValues(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	const secret = "jane.doe@example.com"
	pgErr := &pgconn.PgError{Severity: "ERROR", Code: "22P02", Message: "invalid input syntax: " + secret}
	for name, boom := range map[string]error{
		"postgres": fmt.Errorf("save: %w", pgErr),
		"quoted":   fmt.Errorf("id %q is not valid", secret),
	} {
		msg := kafkago.Message{Topic: "t"}
		cause := processTraced(context.Background(), "t", msg, func(context.Context) error { return boom })
		dlq := &redactDLQ{}
		if err := publishDeadLetter(context.Background(), dlq, "t.dlq", msg, cause); err != nil {
			t.Fatal(err)
		}
		dump := sanitizeErr(cause)
		for _, h := range dlq.msg.Headers {
			dump += " " + string(h.Value)
		}
		for _, span := range rec.Ended() {
			dump += " " + span.Status().Description
			for _, event := range span.Events() {
				for _, kv := range event.Attributes {
					dump += " " + kv.Value.String()
				}
			}
		}
		if strings.Contains(dump, secret) {
			t.Errorf("%s: telemetry carries the value: %s", name, dump)
		}
	}
}
