package analyticsstore

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

// The MemoryStore's regional steering half (the same semantics as
// reader_regional.go).

type bucketRegion struct {
	bucket time.Time
	region string
}

func (a bucketRegion) less(b bucketRegion) bool {
	if !a.bucket.Equal(b.bucket) {
		return a.bucket.Before(b.bucket)
	}
	return a.region < b.region
}

// sortedKeys returns the keys of m ordered by bucket then region.
func sortedKeys[T any](m map[bucketRegion]T) []bucketRegion {
	keys := make([]bucketRegion, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].less(keys[j]) })
	return keys
}

// RegionalMix implements report.Reader.
func (m *MemoryStore) RegionalMix(_ context.Context, r report.Range, b report.Bucket) ([]report.RegionalMix, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := map[bucketRegion]*report.RegionalMix{}
	for _, d := range m.decisions {
		if !inRange(r, d.at) {
			continue
		}
		k := bucketRegion{b.Start(d.at), d.DestinationRegionID}
		row := rows[k]
		if row == nil {
			row = &report.RegionalMix{Bucket: k.bucket, Region: k.region, PolicyVersions: []int{}}
			rows[k] = row
		}
		row.Releases++
		switch {
		case d.InRegion == nil:
			row.UnknownRegion++
		case *d.InRegion:
			row.InRegion++
		default:
			row.OutOfRegion++
		}
		if d.PolicyVersion != nil && !slices.Contains(row.PolicyVersions, *d.PolicyVersion) {
			row.PolicyVersions = append(row.PolicyVersions, *d.PolicyVersion)
			slices.Sort(row.PolicyVersions)
		}
	}
	out := make([]report.RegionalMix, 0, len(rows))
	for _, k := range sortedKeys(rows) {
		out = append(out, *rows[k])
	}
	return out, nil
}

// RegionalCost implements report.Reader.
func (m *MemoryStore) RegionalCost(_ context.Context, r report.Range, b report.Bucket) ([]report.RegionalCost, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type key struct {
		bucketRegion
		outcome int // 0 unknown, 1 in-region, 2 cross-region
	}
	rows := map[key]*report.RegionalCost{}
	for _, d := range m.lastDecisions() {
		if !d.CostComplete || !inRange(r, d.at) {
			continue
		}
		k := key{bucketRegion{b.Start(d.at), d.DestinationRegionID}, outcomeOf(d.InRegion)}
		row := rows[k]
		if row == nil {
			row = &report.RegionalCost{Bucket: k.bucket, Region: k.region, InRegion: d.InRegion}
			rows[k] = row
		}
		row.CostCents += *d.EstimatedCostCents
		row.Units += d.Units
	}
	keys := make([]key, 0, len(rows))
	for k := range rows {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].bucketRegion != keys[j].bucketRegion {
			return keys[i].less(keys[j].bucketRegion)
		}
		return keys[i].outcome < keys[j].outcome
	})
	out := make([]report.RegionalCost, 0, len(keys))
	for _, k := range keys {
		out = append(out, *rows[k])
	}
	return out, nil
}

func outcomeOf(inRegion *bool) int {
	switch {
	case inRegion == nil:
		return 0
	case *inRegion:
		return 1
	}
	return 2
}

// orderFacts is what the twin knows of one order.
type orderFacts struct {
	first    memDecision
	hasFirst bool
	nodes    map[string]bool
	decided  int
	queued   int
}

// firstBefore is the SQL order: instant, assignment id, release number.
func firstBefore(a, b memDecision) bool {
	switch {
	case !a.at.Equal(b.at):
		return a.at.Before(b.at)
	case a.assignment != b.assignment:
		return a.assignment < b.assignment
	}
	return a.ReleaseNo < b.ReleaseNo
}

func (m *MemoryStore) orderFacts() map[string]*orderFacts {
	orders := map[string]*orderFacts{}
	of := func(id string) *orderFacts {
		if orders[id] == nil {
			orders[id] = &orderFacts{nodes: map[string]bool{}}
		}
		return orders[id]
	}
	for _, d := range m.decisions {
		o := of(d.order)
		if !o.hasFirst || firstBefore(d, o.first) {
			o.first, o.hasFirst = d, true
		}
	}
	for _, d := range m.lastDecisions() {
		o := of(d.order)
		o.decided++
		o.nodes[d.NodeID] = true
	}
	for _, q := range m.queued {
		of(q.order).queued++
	}
	return orders
}

// RegionalOrders implements report.Reader.
func (m *MemoryStore) RegionalOrders(_ context.Context, r report.Range, b report.Bucket) ([]report.RegionalOrders, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := map[bucketRegion]*report.RegionalOrders{}
	for _, o := range m.orderFacts() {
		if !o.hasFirst || !inRange(r, o.first.at) || !report.OrderComplete(o.decided, o.queued) {
			continue
		}
		k := bucketRegion{b.Start(o.first.at), o.first.DestinationRegionID}
		row := rows[k]
		if row == nil {
			row = &report.RegionalOrders{Bucket: k.bucket, Region: k.region}
			rows[k] = row
		}
		row.Sourced++
		if report.IsSingleNode(len(o.nodes)) {
			row.SingleNode++
		}
	}
	out := make([]report.RegionalOrders, 0, len(rows))
	for _, k := range sortedKeys(rows) {
		out = append(out, *rows[k])
	}
	return out, nil
}

// UnsourceableOrders implements report.Reader.
func (m *MemoryStore) UnsourceableOrders(_ context.Context, r report.Range, b report.Bucket) ([]report.BucketCount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	orders := map[time.Time]map[string]bool{}
	for _, u := range m.unsourceable {
		if !inRange(r, u.at) {
			continue
		}
		start := b.Start(u.at)
		if orders[start] == nil {
			orders[start] = map[string]bool{}
		}
		orders[start][u.order] = true
	}
	out := make([]report.BucketCount, 0, len(orders))
	for start, set := range orders {
		out = append(out, report.BucketCount{Bucket: start, N: len(set)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bucket.Before(out[j].Bucket) })
	return out, nil
}
