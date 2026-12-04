package report

import (
	"testing"
	"time"
)

// costWeeks seeds one region with the same cost per unit in each of the given
// weeks (offset 0 = mon).
func costWeeks(region string, cents map[int]int64) RegionalFacts {
	var f RegionalFacts
	for off, c := range cents {
		b := mon.Add(time.Duration(off) * wk)
		f.Mix = append(f.Mix, RegionalMix{Bucket: b, Region: region, Releases: 1, InRegion: 1})
		f.Cost = append(f.Cost, RegionalCost{Bucket: b, Region: region, InRegion: ptrBool(true), CostCents: c, Units: 10})
	}
	return f
}

func TestTrailingCostNeedsFourBucketsOfData(t *testing.T) {
	facts := costWeeks("s", map[int]int64{-4: 100, -3: 200, -2: 300, 0: 500}) // -1 is missing
	row, _ := region(Regional(facts, oneWeek(), BucketWeek, Targets{}), mon, "s")
	if row.TrailingCostPerUnit != nil || row.CostVsTrailingPercent != nil {
		t.Fatalf("a gap in the 4 buckets must give null: %v %v", row.TrailingCostPerUnit, row.CostVsTrailingPercent)
	}
	if !near(row.CostPerUnit, f64(50)) {
		t.Fatalf("own cost = %v", row.CostPerUnit)
	}
}

func TestTrailingCostIsTheUnitWeightedMeanOfTheFourBucketsBefore(t *testing.T) {
	facts := costWeeks("s", map[int]int64{-4: 100, -3: 200, -2: 300, -1: 400, 0: 275})
	rows := Regional(facts, oneWeek(), BucketWeek, Targets{})
	row, _ := region(rows, mon, "s")
	if !near(row.TrailingCostPerUnit, f64(25)) { // (100+200+300+400)/(4*10)
		t.Fatalf("trailing = %v", row.TrailingCostPerUnit)
	}
	if !near(row.CostVsTrailingPercent, f64(10)) { // 27.5 vs 25
		t.Fatalf("vs trailing = %v", row.CostVsTrailingPercent)
	}
	if net := network(rows, mon); !near(net.TrailingCostPerUnit, f64(25)) {
		t.Fatalf("network trailing = %v", net.TrailingCostPerUnit)
	}
}

func TestSingleNodeOrdersAndUnsourceable(t *testing.T) {
	facts := RegionalFacts{
		Orders: []RegionalOrders{
			{Bucket: mon, Region: "s", Sourced: 4, SingleNode: 3},
			{Bucket: mon, Region: "n", Sourced: 2, SingleNode: 0},
			{Bucket: mon, Region: "", Sourced: 1, SingleNode: 1}, // order of unknown region: network row only
		},
		Unsourceable: []BucketCount{{Bucket: mon, N: 2}},
	}
	rows := Regional(facts, oneWeek(), BucketWeek, Targets{})
	s, _ := region(rows, mon, "s")
	if s.OrdersSourced != 4 || s.SingleNodeOrders != 3 || !near(s.SingleNodeShare, f64(0.75)) {
		t.Errorf("s = %+v", s)
	}
	if s.UnsourceableOrders != nil {
		t.Errorf("a declaration has no region: the regional field is null, got %d", *s.UnsourceableOrders)
	}
	n, _ := region(rows, mon, "n")
	if !near(n.SingleNodeShare, f64(0)) {
		t.Errorf("n share = %v", n.SingleNodeShare)
	}
	net := network(rows, mon)
	if net.OrdersSourced != 7 || net.SingleNodeOrders != 4 || !near(net.SingleNodeShare, f64(4.0/7)) {
		t.Errorf("network = %+v", net)
	}
	if net.UnsourceableOrders == nil || *net.UnsourceableOrders != 2 {
		t.Errorf("network unsourceable = %v", net.UnsourceableOrders)
	}
}

func TestSingleNodeShareIsNullWithoutSourcedOrders(t *testing.T) {
	facts := RegionalFacts{Unsourceable: []BucketCount{{Bucket: mon, N: 1}}}
	net := network(Regional(facts, oneWeek(), BucketWeek, Targets{}), mon)
	if net.SingleNodeShare != nil || net.OrdersSourced != 0 {
		t.Fatalf("network = %+v", net)
	}
	if net.UnsourceableOrders == nil || *net.UnsourceableOrders != 1 {
		t.Fatalf("unsourceable = %v", net.UnsourceableOrders)
	}
}

func TestFastNodeHitRateIsAlwaysNullUntilF27(t *testing.T) {
	facts := costWeeks("s", map[int]int64{0: 100})
	for _, r := range Regional(facts, oneWeek(), BucketWeek, Targets{}) {
		if FastNodeHitRate(r) != nil {
			t.Fatalf("fastNodeHitRate must be null: %+v", r)
		}
	}
}

func TestOrderCompleteness(t *testing.T) {
	cases := []struct {
		name            string
		decided, queued int
		want            bool
	}{
		{"all groups decided", 2, 2, true},
		{"partly released", 1, 2, false},
		{"no queued row projected", 1, 0, true},
		{"nothing decided", 0, 2, false},
	}
	for _, c := range cases {
		if got := OrderComplete(c.decided, c.queued); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if !IsSingleNode(1) || IsSingleNode(2) || IsSingleNode(0) {
		t.Error("IsSingleNode: exactly one distinct node")
	}
}
