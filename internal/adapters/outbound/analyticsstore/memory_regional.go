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
