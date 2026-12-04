package analyticsstore_test

import (
	"slices"
	"testing"
	"time"

	"github.com/claudioed/order-sourcing/internal/adapters/outbound/analyticsstore"
	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

// The regional steering contract (ADR 0020): ONE suite, run by the
// in-memory twin here and by Postgres (postgres_regional_integration_test.go).

func TestMemoryStoreRegionalContract(t *testing.T) {
	runRegionalContract(t, func(*testing.T) store { return analyticsstore.NewMemoryStore() })
}

var (
	w0      = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC) // Monday: ISO week 0 of the fixture
	w1      = w0.Add(7 * 24 * time.Hour)
	weekRg  = report.Range{From: w0, To: w1.Add(7 * 24 * time.Hour)} // two weeks: the fixture's next-week rows are visible
	weekWin = report.RegionalWindow(weekRg, report.BucketWeek)
)

func runRegionalContract(t *testing.T, newStore func(t *testing.T) store) {
	t.Run("an empty store answers empty, non-nil regional facts", func(t *testing.T) { regionalEmpty(t, newStore(t)) })
	t.Run("regional mix counts every release per bucket and region", func(t *testing.T) { regionalMix(t, newStore(t)) })
	t.Run("regional cost is the last decision with a complete estimate", func(t *testing.T) { regionalCost(t, newStore(t)) })
	t.Run("the day bucket and the week boundary", func(t *testing.T) { regionalBuckets(t, newStore(t)) })
}

// rd is one regional decision of a fixture.
type rd struct {
	assignment, order, node, region string
	release                         int
	at                              time.Time
	inRegion                        *bool
	cost                            *int64
	units                           int
	policy                          *int
	effective                       *int64
	carrier                         string
}

func ip(v int) *int { return &v }

func (sd *seeder) rdecided(d rd) {
	if d.units == 0 {
		d.units = 1
	}
	if d.release == 0 {
		d.release = 1
	}
	sd.apply(report.Event{Kind: report.KindFulfillmentDecided, AssignmentID: d.assignment, OrderID: d.order, GroupNo: 1, OccurredAt: d.at,
		Decision: report.Decision{ReleaseNo: d.release, NodeID: d.node, DestinationRegionID: d.region, InRegion: d.inRegion, Legs: 1,
			EstimatedCostCents: d.cost, CostComplete: d.cost != nil, Units: d.units, CandidateCount: 2, PolicyVersion: d.policy, EffectiveCostCents: d.effective, CarrierAssignmentID: d.carrier}})
}

func regionalEmpty(t *testing.T, s store) {
	mix, err1 := s.RegionalMix(ctx, weekWin, report.BucketWeek)
	cost, err2 := s.RegionalCost(ctx, weekWin, report.BucketWeek)
	for _, err := range []error{err1, err2} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if mix == nil || cost == nil || len(mix)+len(cost) != 0 {
		t.Fatalf("want empty non-nil: %v %v", mix, cost)
	}
}

func regionalMix(t *testing.T, s store) {
	sd := &seeder{t: t, s: s}
	sd.rdecided(rd{assignment: "a1", order: "o1", node: "n1", region: "south", at: w0.Add(10 * time.Hour), inRegion: boolp(true), cost: cents(300), units: 3, policy: ip(1)})
	sd.rdecided(rd{assignment: "a1", order: "o1", node: "n2", region: "south", release: 2, at: w0.Add(30 * time.Hour), inRegion: boolp(false), cost: cents(900), units: 3, policy: ip(2)})
	sd.rdecided(rd{assignment: "a2", order: "o2", node: "n1", region: "south", at: w1.Add(-time.Second), inRegion: boolp(true), cost: cents(60), units: 2}) // Sunday 23:59:59
	sd.rdecided(rd{assignment: "a3", order: "o3", node: "n1", region: "south", at: w1, inRegion: boolp(true)})                                              // Monday 00:00:00: next week
	sd.rdecided(rd{assignment: "a4", order: "o4", node: "n3", region: "", at: w0.Add(time.Hour)})                                                           // unknown region
	sd.rdecided(rd{assignment: "a5", order: "o5", node: "n3", region: "north", at: w0.Add(2 * time.Hour)})                                                  // known destination, unknown outcome

	got, err := s.RegionalMix(ctx, weekWin, report.BucketWeek)
	if err != nil {
		t.Fatal(err)
	}
	want := []report.RegionalMix{
		{Bucket: w0, Region: "", Releases: 1, UnknownRegion: 1, PolicyVersions: []int{}},
		{Bucket: w0, Region: "north", Releases: 1, UnknownRegion: 1, PolicyVersions: []int{}},
		{Bucket: w0, Region: "south", Releases: 3, InRegion: 2, OutOfRegion: 1, PolicyVersions: []int{1, 2}},
		{Bucket: w1, Region: "south", Releases: 1, InRegion: 1, PolicyVersions: []int{}},
	}
	if !equalMix(got, want) {
		t.Fatalf("mix = %+v\nwant  %+v", got, want)
	}
}

func equalMix(a, b []report.RegionalMix) bool {
	return slices.EqualFunc(a, b, func(x, y report.RegionalMix) bool {
		return x.Bucket.Equal(y.Bucket) && x.Region == y.Region && x.Releases == y.Releases && x.InRegion == y.InRegion &&
			x.OutOfRegion == y.OutOfRegion && x.UnknownRegion == y.UnknownRegion && slices.Equal(x.PolicyVersions, y.PolicyVersions)
	})
}

func regionalCost(t *testing.T, s store) {
	sd := &seeder{t: t, s: s}
	sd.rdecided(rd{assignment: "a1", order: "o1", node: "n1", region: "south", at: w0.Add(10 * time.Hour), inRegion: boolp(true), cost: cents(300), units: 3}) // superseded
	sd.rdecided(rd{assignment: "a1", order: "o1", node: "n2", region: "south", release: 2, at: w0.Add(30 * time.Hour), inRegion: boolp(false), cost: cents(900), units: 3})
	sd.rdecided(rd{assignment: "a2", order: "o2", node: "n1", region: "south", at: w0.Add(11 * time.Hour), inRegion: boolp(true), cost: cents(60), units: 2})
	sd.rdecided(rd{assignment: "a3", order: "o3", node: "n1", region: "south", at: w0.Add(12 * time.Hour), inRegion: boolp(true)})     // incomplete: no cost row
	sd.rdecided(rd{assignment: "a4", order: "o4", node: "n1", region: "north", at: w0.Add(13 * time.Hour), cost: cents(40), units: 4}) // unknown outcome

	got, err := s.RegionalCost(ctx, weekWin, report.BucketWeek)
	if err != nil {
		t.Fatal(err)
	}
	type k struct {
		region string
		in     string
	}
	key := func(c report.RegionalCost) k {
		switch {
		case c.InRegion == nil:
			return k{c.Region, "unknown"}
		case *c.InRegion:
			return k{c.Region, "in"}
		}
		return k{c.Region, "cross"}
	}
	have := map[k][2]int64{}
	for _, c := range got {
		if !c.Bucket.Equal(w0) {
			t.Fatalf("bucket %v", c.Bucket)
		}
		have[key(c)] = [2]int64{c.CostCents, int64(c.Units)}
	}
	want := map[k][2]int64{{"south", "cross"}: {900, 3}, {"south", "in"}: {60, 2}, {"north", "unknown"}: {40, 4}}
	if len(have) != len(want) || len(got) != len(want) {
		t.Fatalf("cost = %+v", got)
	}
	for kk, v := range want {
		if have[kk] != v {
			t.Errorf("%v = %v, want %v", kk, have[kk], v)
		}
	}
}

func regionalBuckets(t *testing.T, s store) {
	sd := &seeder{t: t, s: s}
	sd.rdecided(rd{assignment: "a1", order: "o1", node: "n1", region: "south", at: w0.Add(5 * time.Hour), inRegion: boolp(true)})
	sd.rdecided(rd{assignment: "a2", order: "o2", node: "n1", region: "south", at: w0.Add(29 * time.Hour), inRegion: boolp(true)})
	got, err := s.RegionalMix(ctx, weekWin, report.BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].Bucket.Equal(w0) || !got[1].Bucket.Equal(w0.Add(24*time.Hour)) {
		t.Fatalf("day buckets = %+v", got)
	}
	wk, _ := s.RegionalMix(ctx, weekWin, report.BucketWeek)
	if len(wk) != 1 || wk[0].Releases != 2 || !wk[0].Bucket.Equal(w0) {
		t.Fatalf("week bucket = %+v", wk)
	}
}
