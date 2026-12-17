package telemetry

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/claudioed/order-sourcing/internal/application/ports"
)

// contradictingCancelAnswerName is the instrument of the vendor cancel answers
// that contradict the group's state (ADR 0024), exported to Prometheus as
// ordersourcing_cancel_answer_contradicting_total{answer}.
const contradictingCancelAnswerName = "ordersourcing.cancel.answer.contradicting"

var answerKey = attribute.Key("answer")

// CancelAnswerMetrics implements ports.CancelAnswerMetrics against the global
// MeterProvider (a no-op until Setup installs a real one).
type CancelAnswerMetrics struct{ contradicting metric.Int64Counter }

var _ ports.CancelAnswerMetrics = (*CancelAnswerMetrics)(nil)

// NewCancelAnswerMetrics registers the counter. Call it after Setup so the
// instrument binds to the real MeterProvider.
func NewCancelAnswerMetrics() (*CancelAnswerMetrics, error) {
	c, err := otel.Meter(meterName).Int64Counter(contradictingCancelAnswerName, metric.WithUnit("{answer}"),
		metric.WithDescription("Vendor cancel answers that contradict the group, by answer: GRANTED for a committed group "+
			"(the vendor cancelled a purchase order the group ships on), REFUSED for a cancelled group (the answer timeout "+
			"cancelled it and the vendor will ship it). Expect it to stay near zero."))
	if err != nil {
		return nil, err
	}
	return &CancelAnswerMetrics{contradicting: c}, nil
}

// ContradictingCancelAnswer counts one answer that contradicts the group.
func (m *CancelAnswerMetrics) ContradictingCancelAnswer(ctx context.Context, answer string) {
	m.contradicting.Add(ctx, 1, metric.WithAttributes(answerKey.String(answer)))
}
