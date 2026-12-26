//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/claudioed/order-sourcing/internal/adapters/outbound/postgres"
	"github.com/claudioed/order-sourcing/internal/testing/pgtest"
)

// Postgres error texts quote argument values: no span may carry them.
func TestFailedQuerySpanCarriesNoPostgresErrorText(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
	ctx, parent := provider.Tracer("test").Start(context.Background(), "parent")

	pool, err := postgres.NewPool(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	const secret = "jane.doe@example.com"
	var got int
	if err := pool.QueryRow(ctx, "SELECT CAST($1::text AS int)", secret).Scan(&got); err == nil {
		t.Fatal("want a cast error")
	}
	parent.End()

	sqlstate := false
	for _, span := range rec.Ended() {
		dump := span.Status().Description + fmt.Sprint(span.Events(), span.Attributes())
		for _, event := range span.Events() {
			for _, kv := range event.Attributes {
				dump += " " + kv.Value.String()
			}
		}
		for _, kv := range span.Attributes() {
			dump += " " + kv.Value.String()
		}
		sqlstate = sqlstate || strings.Contains(dump, "22P02")
		if strings.Contains(dump, secret) {
			t.Errorf("span %q carries the value: %s", span.Name(), dump)
		}
	}
	if !sqlstate {
		t.Error("no span keeps the SQLSTATE")
	}
}
