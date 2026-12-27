package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/claudioed/order-sourcing/internal/domain/network"
)

const disruptionColumns = `disruption_id, revision, node_ids, lane_ids, region_ids, starts_at, ends_at, ended`

func scanDisruption(row pgx.Row) (network.Disruption, error) {
	var d network.Disruption
	var starts, ends *time.Time
	err := row.Scan(&d.ID, &d.Revision, &d.NodeIDs, &d.LaneIDs, &d.RegionIDs, &starts, &ends, &d.Ended)
	d.StartsAt, d.EndsAt = tp(starts), tp(ends)
	// An empty list reads back as nil, as it was never set.
	d.NodeIDs, d.LaneIDs, d.RegionIDs = nilIfEmpty(d.NodeIDs), nilIfEmpty(d.LaneIDs), nilIfEmpty(d.RegionIDs)
	return d, err
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// GetDisruption implements ports.ReadModels.
func (r *ReadModels) GetDisruption(ctx context.Context, id string) (network.Disruption, error) {
	d, err := scanDisruption(queryFor(ctx, r.pool).QueryRow(ctx, `SELECT `+disruptionColumns+` FROM rm_disruptions WHERE disruption_id = $1`, id))
	return d, miss(err)
}

// PutDisruption implements ports.ReadModels.
func (r *ReadModels) PutDisruption(ctx context.Context, d network.Disruption) error {
	_, err := queryFor(ctx, r.pool).Exec(ctx, `INSERT INTO rm_disruptions (`+disruptionColumns+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (disruption_id) DO UPDATE SET revision=$2, node_ids=$3, lane_ids=$4, region_ids=$5, starts_at=$6, ends_at=$7, ended=$8`,
		d.ID, d.Revision, orEmpty(d.NodeIDs), orEmpty(d.LaneIDs), orEmpty(d.RegionIDs), nullTime(d.StartsAt), nullTime(d.EndsAt), d.Ended)
	return wrap("put disruption", err)
}

// loadDisruptions reads the disruptions that can still affect a path.
func loadDisruptions(ctx context.Context, db querier, now time.Time) ([]network.Disruption, error) {
	return collect(ctx, db, `SELECT `+disruptionColumns+` FROM rm_disruptions WHERE NOT ended AND ends_at > $1 ORDER BY disruption_id`,
		func(r pgx.Rows) (network.Disruption, error) { return scanDisruption(r) }, now)
}
