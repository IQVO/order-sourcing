package usecases

import (
	"context"

	"github.com/claudioed/order-sourcing/internal/domain/network"
)

// DisruptionForecast applies DisruptionDeclared and DisruptionRevised: the
// newer revision wins and an ended disruption stays ended (ADR 0027).
func (p *Projector) DisruptionForecast(ctx context.Context, m Meta, d network.Disruption) error {
	return p.disruption(ctx, m, d.ID, func(row *network.Disruption) bool { return row.ApplyForecast(d) })
}

// DisruptionEnded applies DisruptionEnded.
func (p *Projector) DisruptionEnded(ctx context.Context, m Meta, disruptionID string, revision int) error {
	return p.disruption(ctx, m, disruptionID, func(row *network.Disruption) bool {
		row.ID = disruptionID
		return row.ApplyEnded(revision)
	})
}

func (p *Projector) disruption(ctx context.Context, m Meta, id string, apply func(*network.Disruption) bool) error {
	return p.project(ctx, m, func(ctx context.Context) error {
		return upsert(ctx, func(ctx context.Context) (network.Disruption, error) { return p.ReadModels.GetDisruption(ctx, id) },
			p.ReadModels.PutDisruption, apply)
	})
}
