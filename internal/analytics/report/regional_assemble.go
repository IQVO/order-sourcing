package report

import (
	"math"
	"slices"
	"sort"
	"time"
)

// RegionalRow is one row of the regional steering report: a bucket and either
// a destination region or, with Network set, the whole network (Region "").
// Every share, mean and rate is nil when its denominator is 0 (ADR 0013).
type RegionalRow struct {
	Bucket  time.Time
	Region  string
	Network bool

	Releases              int
	InRegionReleases      int
	CrossRegionReleases   int
	UnknownRegionReleases int
	InRegionShare         *float64
	TargetShare           *float64
	// GapPoints is the target minus the share, in percentage points.
	GapPoints              *float64
	CostPerUnit            *float64
	InRegionCostPerUnit    *float64
	CrossRegionCostPerUnit *float64
	// InRegionPremium is in-region minus cross-region cost per unit; negative
	// when in-region is the cheaper.
	InRegionPremium *float64
	PolicyVersions  []int

	OrdersSourced    int
	SingleNodeOrders int
	SingleNodeShare  *float64
	// UnsourceableOrders is nil on a region row: a declaration has no region.
	UnsourceableOrders    *int
	TrailingCostPerUnit   *float64
	CostVsTrailingPercent *float64
}

type rowKey struct {
	bucket  time.Time
	region  string
	network bool
}

// acc accumulates the facts of one row key.
type acc struct {
	mix                RegionalMix
	versions           map[int]bool
	costCents, inCents int64
	crossCents         int64
	units, inUnits     int
	crossUnits         int
	sourced, single    int
	unsourceable       int
	hasUnsourceable    bool
}

type accs map[rowKey]*acc

func (m accs) at(k rowKey) *acc {
	a := m[k]
	if a == nil {
		a = &acc{versions: map[int]bool{}}
		m[k] = a
	}
	return a
}

// keys are the rows a fact lands in: its region's (unless unknown) and the
// network row of its bucket.
func keys(bucket time.Time, region string) []rowKey {
	out := []rowKey{{bucket: bucket, network: true}}
	if region != "" {
		out = append(out, rowKey{bucket: bucket, region: region})
	}
	return out
}

func (m accs) addMix(f RegionalMix) {
	for _, k := range keys(f.Bucket, f.Region) {
		a := m.at(k)
		a.mix.Releases += f.Releases
		a.mix.InRegion += f.InRegion
		a.mix.OutOfRegion += f.OutOfRegion
		a.mix.UnknownRegion += f.UnknownRegion
		for _, v := range f.PolicyVersions {
			a.versions[v] = true
		}
	}
}

func (m accs) addCost(f RegionalCost) {
	for _, k := range keys(f.Bucket, f.Region) {
		a := m.at(k)
		a.costCents += f.CostCents
		a.units += f.Units
		switch {
		case f.InRegion == nil:
		case *f.InRegion:
			a.inCents, a.inUnits = a.inCents+f.CostCents, a.inUnits+f.Units
		default:
			a.crossCents, a.crossUnits = a.crossCents+f.CostCents, a.crossUnits+f.Units
		}
	}
}

func (m accs) addOrders(f RegionalOrders) {
	for _, k := range keys(f.Bucket, f.Region) {
		a := m.at(k)
		a.sourced += f.Sourced
		a.single += f.SingleNode
	}
}

func (m accs) addUnsourceable(f BucketCount) {
	a := m.at(rowKey{bucket: f.Bucket, network: true})
	a.unsourceable += f.N
	a.hasUnsourceable = true
}

// Regional assembles the rows of the report from the store's counts over
// RegionalWindow(rg, b): only buckets that start inside rg are returned, the
// buckets before feed the trailing cost baseline. Rows are ordered by bucket,
// the network row first, then the regions by name.
func Regional(f RegionalFacts, rg Range, b Bucket, t Targets) []RegionalRow {
	m := accs{}
	for _, x := range f.Mix {
		m.addMix(x)
	}
	for _, x := range f.Cost {
		m.addCost(x)
	}
	for _, x := range f.Orders {
		m.addOrders(x)
	}
	for _, x := range f.Unsourceable {
		m.addUnsourceable(x)
	}
	first := b.Start(rg.From)
	out := []RegionalRow{}
	for k, a := range m {
		if k.bucket.Before(first) || !k.bucket.Before(rg.To) {
			continue
		}
		out = append(out, m.row(k, a, b, t))
	}
	sort.Slice(out, func(i, j int) bool { return rowLess(out[i], out[j]) })
	return out
}

func rowLess(a, b RegionalRow) bool {
	if !a.Bucket.Equal(b.Bucket) {
		return a.Bucket.Before(b.Bucket)
	}
	if a.Network != b.Network {
		return a.Network
	}
	return a.Region < b.Region
}

func (m accs) row(k rowKey, a *acc, b Bucket, t Targets) RegionalRow {
	r := RegionalRow{
		Bucket: k.bucket, Region: k.region, Network: k.network,
		Releases: a.mix.Releases, InRegionReleases: a.mix.InRegion, CrossRegionReleases: a.mix.OutOfRegion, UnknownRegionReleases: a.mix.UnknownRegion,
		InRegionShare:       Share(a.mix.InRegion, a.mix.InRegion+a.mix.OutOfRegion),
		CostPerUnit:         CostPerUnit(a.costCents, a.units),
		InRegionCostPerUnit: CostPerUnit(a.inCents, a.inUnits), CrossRegionCostPerUnit: CostPerUnit(a.crossCents, a.crossUnits),
		OrdersSourced: a.sourced, SingleNodeOrders: a.single, SingleNodeShare: Share(a.single, a.sourced),
		PolicyVersions: sortedVersions(a.versions),
	}
	r.TargetShare = t.ForRegion(k.region)
	if k.network {
		r.TargetShare = t.ForNetwork()
		if a.hasUnsourceable {
			n := a.unsourceable
			r.UnsourceableOrders = &n
		}
	}
	r.GapPoints = gapPoints(r.TargetShare, r.InRegionShare)
	r.InRegionPremium = diff(r.InRegionCostPerUnit, r.CrossRegionCostPerUnit)
	r.TrailingCostPerUnit = m.trailing(k, b)
	r.CostVsTrailingPercent = percentOver(r.CostPerUnit, r.TrailingCostPerUnit)
	return r
}

// trailing is the cost per unit over the TrailingBuckets before k's bucket for
// the same region (or the network); nil unless every one of them has units.
func (m accs) trailing(k rowKey, b Bucket) *float64 {
	var cents int64
	var units int
	for i := 1; i <= TrailingBuckets(); i++ {
		p := k
		p.bucket = b.Add(k.bucket, -i)
		a := m[p]
		if a == nil || a.units <= 0 {
			return nil
		}
		cents += a.costCents
		units += a.units
	}
	return CostPerUnit(cents, units)
}

func gapPoints(target, share *float64) *float64 {
	d := diff(target, share)
	if d == nil {
		return nil
	}
	v := math.Round(*d*100*1e6) / 1e6 // percentage points, without float noise
	return &v
}

func diff(a, b *float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	v := *a - *b
	return &v
}

// percentOver is (v - base) / base as a percentage; nil unless both exist and
// base is not 0.
func percentOver(v, base *float64) *float64 {
	if v == nil || base == nil || *base == 0 {
		return nil
	}
	p := (*v - *base) / *base * 100
	return &p
}

func sortedVersions(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	slices.Sort(out)
	return out
}
