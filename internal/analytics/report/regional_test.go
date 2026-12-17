package report

import (
	"errors"
	"slices"
	"testing"
	"time"
)

var (
	mon = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC) // an ISO Monday
	wk  = 7 * 24 * time.Hour
)

func TestParseBucket(t *testing.T) {
	for raw, want := range map[string]Bucket{"": BucketWeek, "week": BucketWeek, "day": BucketDay} {
		if got, err := ParseBucket(raw); err != nil || got != want {
			t.Errorf("ParseBucket(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	err := func() error { _, e := ParseBucket("month"); return e }()
	if !errors.Is(err, ErrInvalidBucket) || !IsParameterError(err) {
		t.Fatalf("month: %v, want a bucket parameter error", err)
	}
}

func TestBucketStartIsTheIsoWeekInUTC(t *testing.T) {
	sunLast := mon.Add(7*24*time.Hour - time.Second) // Sunday 23:59:59
	cases := []struct {
		name string
		b    Bucket
		at   time.Time
		want time.Time
	}{
		{"monday midnight starts its week", BucketWeek, mon, mon},
		{"sunday 23:59:59 is still the week", BucketWeek, sunLast, mon},
		{"next monday midnight is the next week", BucketWeek, mon.Add(wk), mon.Add(wk)},
		{"a wednesday", BucketWeek, mon.Add(57 * time.Hour), mon},
		{"a sunday midnight", BucketWeek, mon.Add(6 * 24 * time.Hour), mon},
		{"day truncates", BucketDay, mon.Add(57 * time.Hour), mon.Add(48 * time.Hour)},
		{"non UTC input is read in UTC", BucketWeek, sunLast.In(time.FixedZone("x", -3*3600)), mon},
	}
	for _, c := range cases {
		if got := c.b.Start(c.at); !got.Equal(c.want) {
			t.Errorf("%s: Start = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBucketAdd(t *testing.T) {
	if got := BucketWeek.Add(mon, -4); !got.Equal(mon.Add(-4 * wk)) {
		t.Errorf("week add: %v", got)
	}
	if got := BucketDay.Add(mon, 3); !got.Equal(mon.Add(72 * time.Hour)) {
		t.Errorf("day add: %v", got)
	}
}

func TestRegionalWindowAddsTheTrailingBucketsAndWholeEdgeWeeks(t *testing.T) {
	rg := Range{From: mon.Add(2 * 24 * time.Hour), To: mon.Add(10 * 24 * time.Hour)} // Wed .. Tue (to exclusive Wed)
	w := RegionalWindow(rg, BucketWeek)
	if !w.From.Equal(mon.Add(-4*wk)) || !w.To.Equal(mon.Add(2*wk)) {
		t.Fatalf("window = %v..%v", w.From, w.To)
	}
	d := RegionalWindow(rg, BucketDay)
	if !d.From.Equal(rg.From.Add(-4*24*time.Hour)) || !d.To.Equal(rg.To) {
		t.Fatalf("day window = %v..%v", d.From, d.To)
	}
}

func f64(v float64) *float64 { return &v }

func near(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	d := *a - *b
	return d < 1e-9 && d > -1e-9
}

func region(rows []RegionalRow, bucket time.Time, region string) (RegionalRow, bool) {
	for _, r := range rows {
		if r.Bucket.Equal(bucket) && r.Region == region {
			return r, true
		}
	}
	return RegionalRow{}, false
}

func network(rows []RegionalRow, bucket time.Time) RegionalRow {
	for _, r := range rows {
		if r.Bucket.Equal(bucket) && r.Network {
			return r
		}
	}
	return RegionalRow{}
}

func oneWeek() Range { return Range{From: mon, To: mon.Add(wk)} }

func southNorthFacts() RegionalFacts {
	return RegionalFacts{
		Mix: []RegionalMix{
			{Bucket: mon, Region: "south", Releases: 10, InRegion: 6, OutOfRegion: 2, UnknownRegion: 2, PolicyVersions: []int{2, 1}},
			{Bucket: mon, Region: "north", Releases: 4, InRegion: 4},
			{Bucket: mon, Region: "", Releases: 1, UnknownRegion: 1},
		},
		Cost: []RegionalCost{
			{Bucket: mon, Region: "south", InRegion: ptrBool(true), CostCents: 600, Units: 6},
			{Bucket: mon, Region: "south", InRegion: ptrBool(false), CostCents: 1000, Units: 5},
			{Bucket: mon, Region: "north", InRegion: ptrBool(true), CostCents: 400, Units: 4},
		},
	}
}

func southNorthRows(t *testing.T) []RegionalRow {
	t.Helper()
	targets, err := ParseTargets("south=7500", "")
	if err != nil {
		t.Fatal(err)
	}
	return Regional(southNorthFacts(), oneWeek(), BucketWeek, targets)
}

func TestRegionalCountsSharesAndTargetGap(t *testing.T) {
	s, ok := region(southNorthRows(t), mon, "south")
	if !ok {
		t.Fatal("no south row")
	}
	if s.Releases != 10 || s.InRegionReleases != 6 || s.CrossRegionReleases != 2 || s.UnknownRegionReleases != 2 {
		t.Errorf("counts = %+v", s)
	}
	if !near(s.InRegionShare, f64(0.75)) || !near(s.TargetShare, f64(0.75)) || !near(s.GapPoints, f64(0)) {
		t.Errorf("share %v target %v gap %v", s.InRegionShare, s.TargetShare, s.GapPoints)
	}
	if !slices.Equal(s.PolicyVersions, []int{1, 2}) {
		t.Errorf("versions = %v", s.PolicyVersions)
	}
}

func TestRegionalCostsAndANegativePremium(t *testing.T) {
	s, _ := region(southNorthRows(t), mon, "south")
	if !near(s.CostPerUnit, f64(1600.0/11)) || !near(s.InRegionCostPerUnit, f64(100)) || !near(s.CrossRegionCostPerUnit, f64(200)) {
		t.Errorf("costs %v %v %v", s.CostPerUnit, s.InRegionCostPerUnit, s.CrossRegionCostPerUnit)
	}
	if !near(s.InRegionPremium, f64(-100)) { // negative: in-region is cheaper
		t.Errorf("premium = %v", s.InRegionPremium)
	}
}

func TestRegionalOneSideMissingAndNoTarget(t *testing.T) {
	n, _ := region(southNorthRows(t), mon, "north")
	if n.TargetShare != nil || n.GapPoints != nil || !near(n.InRegionShare, f64(1)) {
		t.Errorf("north without a target: %+v", n)
	}
	if n.CrossRegionCostPerUnit != nil || n.InRegionPremium != nil {
		t.Errorf("one side missing must be null: %+v", n)
	}
}

func TestRegionalNetworkRow(t *testing.T) {
	net := network(southNorthRows(t), mon)
	if net.Releases != 15 || net.UnknownRegionReleases != 3 || !near(net.InRegionShare, f64(10.0/12)) || net.TargetShare != nil {
		t.Errorf("network = %+v", net)
	}
	if net.Region != "" || !net.Network {
		t.Errorf("network row identity: %+v", net)
	}
}

func ptrBool(b bool) *bool { return &b }

func TestRegionalNoKnownRegionAndDefaultTarget(t *testing.T) {
	targets, _ := ParseTargets("", "8000")
	facts := RegionalFacts{Mix: []RegionalMix{{Bucket: mon, Region: "east", Releases: 3, UnknownRegion: 3}}}
	rows := Regional(facts, oneWeek(), BucketWeek, targets)
	e, _ := region(rows, mon, "east")
	if e.InRegionShare != nil || e.GapPoints != nil {
		t.Errorf("no known-region release: share %v gap %v must be null", e.InRegionShare, e.GapPoints)
	}
	if !near(e.TargetShare, f64(0.8)) {
		t.Errorf("default target = %v", e.TargetShare)
	}
	if e.CostPerUnit != nil {
		t.Errorf("no cost: %v", e.CostPerUnit)
	}
}

func TestRegionalGapIsTargetMinusShareInPoints(t *testing.T) {
	targets, _ := ParseTargets("s=9000", "")
	facts := RegionalFacts{Mix: []RegionalMix{{Bucket: mon, Region: "s", Releases: 10, InRegion: 6, OutOfRegion: 4}}}
	s, _ := region(Regional(facts, oneWeek(), BucketWeek, targets), mon, "s")
	if !near(s.GapPoints, f64(30)) {
		t.Errorf("gap = %v, want 30 points", s.GapPoints)
	}
}

func TestRegionalRowsOutsideTheRangeAreDroppedAndOrdered(t *testing.T) {
	prev := mon.Add(-wk)
	facts := RegionalFacts{Mix: []RegionalMix{
		{Bucket: mon, Region: "b", Releases: 1, InRegion: 1},
		{Bucket: mon, Region: "a", Releases: 1, InRegion: 1},
		{Bucket: prev, Region: "a", Releases: 9, InRegion: 9},
		{Bucket: mon.Add(wk), Region: "a", Releases: 9, InRegion: 9},
	}}
	rows := Regional(facts, oneWeek(), BucketWeek, Targets{})
	var got []string
	for _, r := range rows {
		got = append(got, r.Region)
		if !r.Bucket.Equal(mon) {
			t.Errorf("row of bucket %v outside the range", r.Bucket)
		}
	}
	if !slices.Equal(got, []string{"", "a", "b"}) { // network row first, then regions
		t.Fatalf("order = %q", got)
	}
}

// A cost with an unknown in-region outcome counts in the total only: it is
// neither the in-region nor the cross-region mean.
func TestRegionalCostOfAnUnknownOutcomeCountsInTheTotalOnly(t *testing.T) {
	facts := RegionalFacts{
		Mix:  []RegionalMix{{Bucket: mon, Region: "s", Releases: 2, InRegion: 1}},
		Cost: []RegionalCost{{Bucket: mon, Region: "s", CostCents: 90, Units: 3}, {Bucket: mon, Region: "s", InRegion: ptrBool(true), CostCents: 10, Units: 1}},
	}
	s, _ := region(Regional(facts, oneWeek(), BucketWeek, Targets{}), mon, "s")
	if !near(s.CostPerUnit, f64(25)) || !near(s.InRegionCostPerUnit, f64(10)) || s.CrossRegionCostPerUnit != nil {
		t.Fatalf("costs = %v %v %v", s.CostPerUnit, s.InRegionCostPerUnit, s.CrossRegionCostPerUnit)
	}
}
