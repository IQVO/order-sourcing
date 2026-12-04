package analyticsstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

// The regional steering reads (ADR 0020, ADR 0021). SQL only counts and sums:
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

// regionalOrdersSQL: an order is sourced when every queued group has a
// decision; it is single-node when the LAST decisions of its assignments name
// one distinct node (a follower carries its carrier's node). It lands in the
// bucket and region of its first decision (ADR 0021).
const regionalOrdersSQL = `
	WITH last AS (
		SELECT DISTINCT ON (assignment_id) assignment_id, order_id, node_id
		FROM sourcing_decisions
		ORDER BY assignment_id, release_no DESC
	), decided AS (
		SELECT order_id, count(*) AS assignments, count(DISTINCT node_id) AS nodes FROM last GROUP BY order_id
	), queued AS (
		SELECT order_id, count(DISTINCT assignment_id) AS groups FROM queued_groups GROUP BY order_id
	), first_decision AS (
		SELECT DISTINCT ON (order_id) order_id, decided_at, destination_region_id
		FROM sourcing_decisions
		ORDER BY order_id, decided_at, assignment_id, release_no
	)
	SELECT date_trunc($3::text, f.decided_at AT TIME ZONE 'UTC'), COALESCE(f.destination_region_id, ''),
	       count(*), count(*) FILTER (WHERE d.nodes = 1)
	FROM decided d
	JOIN first_decision f USING (order_id)
	LEFT JOIN queued q USING (order_id)
	WHERE d.assignments >= COALESCE(q.groups, 0) AND f.decided_at >= $1 AND f.decided_at < $2
	GROUP BY 1, 2
	ORDER BY 1, 2`

// RegionalOrders implements report.Reader.
func (r *Reader) RegionalOrders(ctx context.Context, rg report.Range, b report.Bucket) ([]report.RegionalOrders, error) {
	return collect(ctx, r.pool, regionalOrdersSQL, func(rows pgx.Rows) (report.RegionalOrders, error) {
		var o report.RegionalOrders
		err := rows.Scan(&o.Bucket, &o.Region, &o.Sourced, &o.SingleNode)
		o.Bucket = o.Bucket.UTC()
		return o, err
	}, rg.From, rg.To, string(b))
}

// unsourceableOrdersSQL counts the distinct orders with an unsourceable
// declaration per bucket of the declaration.
const unsourceableOrdersSQL = `
	SELECT date_trunc($3::text, declared_at AT TIME ZONE 'UTC'), count(DISTINCT order_id)
	FROM unsourceable_declarations
	WHERE declared_at >= $1 AND declared_at < $2
	GROUP BY 1
	ORDER BY 1`

// UnsourceableOrders implements report.Reader.
func (r *Reader) UnsourceableOrders(ctx context.Context, rg report.Range, b report.Bucket) ([]report.BucketCount, error) {
	return collect(ctx, r.pool, unsourceableOrdersSQL, func(rows pgx.Rows) (report.BucketCount, error) {
		var c report.BucketCount
		err := rows.Scan(&c.Bucket, &c.N)
		c.Bucket = c.Bucket.UTC()
		return c, err
	}, rg.From, rg.To, string(b))
}
