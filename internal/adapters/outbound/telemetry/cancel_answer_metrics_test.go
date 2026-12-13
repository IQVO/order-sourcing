package telemetry_test

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/claudioed/order-sourcing/internal/adapters/outbound/telemetry"
)

func TestCancelAnswerMetricsCountContradictingAnswersByAnswer(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(previous) })

	m, err := telemetry.NewCancelAnswerMetrics()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m.ContradictingCancelAnswer(ctx, "GRANTED")
	m.ContradictingCancelAnswer(ctx, "REFUSED")
	m.ContradictingCancelAnswer(ctx, "REFUSED")

	var collected metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &collected); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, scope := range collected.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name != "ordersourcing.cancel.answer.contradicting" {
				continue
			}
			for _, dp := range metric.Data.(metricdata.Sum[int64]).DataPoints {
				answer, _ := dp.Attributes.Value(attribute.Key("answer"))
				got[answer.AsString()] = dp.Value
			}
		}
	}
	if len(got) != 2 || got["GRANTED"] != 1 || got["REFUSED"] != 2 {
		t.Fatalf("contradicting answers = %v, want GRANTED 1, REFUSED 2", got)
	}
}
