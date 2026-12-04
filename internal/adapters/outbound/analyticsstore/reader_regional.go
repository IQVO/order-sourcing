package analyticsstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

// The regional steering reads (ADR 0020). SQL only counts and sums:
// the bucket is date_trunc of the UTC business instant ('week' is the ISO week,
// Monday first), every share and rule lives in internal/analytics/report.
// $1 from, $2 to, $3 the bucket name.

// regionalMixSQL counts every decision (release) per bucket and destination
// region; ” is an unknown region.
const regionalMixSQL = `
	SELECT date_trunc($3::text, decided_at AT TIME ZONE 'UTC') AS bucket, COALESCE(destination_region_id, '') AS region,
	       count(*), count(*) FILTER (WHERE in_region), count(*) FILTER (WHERE NOT in_region), count(*) FILTER (WHERE in_region IS NULL),
	       COALESCE(array_agg(DISTINCT policy_version) FILTER (WHERE policy_version IS NOT NULL), '{}')::int4[]
	FROM sourcing_decisions
	WHERE decided_at >= $1 AND decided_at < $2
	GROUP BY 1, 2
	ORDER BY 1, 2`

// RegionalMix implements report.Reader.
func (r *Reader) RegionalMix(ctx context.Context, rg report.Range, b report.Bucket) ([]report.RegionalMix, error) {
	return collect(ctx, r.pool, regionalMixSQL, func(rows pgx.Rows) (report.RegionalMix, error) {
		var m report.RegionalMix
		var versions []int32
		err := rows.Scan(&m.Bucket, &m.Region, &m.Releases, &m.InRegion, &m.OutOfRegion, &m.UnknownRegion, &versions)
		m.Bucket = m.Bucket.UTC()
		m.PolicyVersions = make([]int, 0, len(versions))
		for _, v := range versions {
			m.PolicyVersions = append(m.PolicyVersions, int(v))
		}
		return m, err
	}, rg.From, rg.To, string(b))
}

// regionalCostSQL sums cents and units of the LAST decision of each assignment
// (highest releaseNo, ADR 0013) with a complete estimate, per bucket, region
// and in-region outcome.
const regionalCostSQL = `
	WITH last AS (
		SELECT DISTINCT ON (assignment_id) assignment_id, decided_at, destination_region_id, in_region, cost_complete, estimated_cost_cents, units
		FROM sourcing_decisions
		ORDER BY assignment_id, release_no DESC
	)
	SELECT date_trunc($3::text, decided_at AT TIME ZONE 'UTC'), COALESCE(destination_region_id, ''), in_region,
	       sum(estimated_cost_cents)::bigint, sum(units)::bigint
	FROM last
	WHERE cost_complete AND decided_at >= $1 AND decided_at < $2
	GROUP BY 1, 2, 3
	ORDER BY 1, 2, 3`

// RegionalCost implements report.Reader.
func (r *Reader) RegionalCost(ctx context.Context, rg report.Range, b report.Bucket) ([]report.RegionalCost, error) {
	return collect(ctx, r.pool, regionalCostSQL, func(rows pgx.Rows) (report.RegionalCost, error) {
		var c report.RegionalCost
		var units int64
		err := rows.Scan(&c.Bucket, &c.Region, &c.InRegion, &c.CostCents, &units)
		c.Bucket, c.Units = c.Bucket.UTC(), int(units)
		return c, err
	}, rg.From, rg.To, string(b))
}
