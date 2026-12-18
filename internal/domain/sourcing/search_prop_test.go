package sourcing

import (
	"cmp"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/order-sourcing/internal/domain/assignment"
	"github.com/claudioed/order-sourcing/internal/domain/network"
)

// pbtWorld draws a small network: up to four vendor fulfilment centres, one sortation centre and one
// delivery station, with departures, delivery waves, lanes, listings, scorecards and book pressure
// in random (and sometimes broken: cancelled, full, unscheduled) shape.
func pbtWorld(t *rapid.T) World {
	w := World{
		Nodes: map[string]network.Node{}, Lanes: map[string]network.Lane{}, Discontinued: map[string]bool{},
		Scorecards: map[string]network.Scorecard{},
		Area:       network.ServiceArea{PostalPrefix: "30301", StationID: "ds-1", RegionID: rapid.SampledFrom([]string{"r1", "r2", ""}).Draw(t, "areaRegion"), Version: 1},
	}
	if rapid.IntRange(0, 30).Draw(t, "noStation") == 0 {
		w.Area.StationID = ""
	}
	w.Nodes["sc-1"] = network.Node{ID: "sc-1", Type: "SORTATION_CENTER", Status: network.StatusActive, SortDwellMinutes: rapid.IntRange(0, 60).Draw(t, "dwell")}
	fcs := rapid.IntRange(1, 4).Draw(t, "fcs")
	for i := 1; i <= fcs; i++ {
		pbtNode(t, &w, fmt.Sprintf("fc-%d", i))
	}
	pbtDepartures(t, &w)
	pbtWaves(t, &w)
	for _, id := range []string{"l1", "l2", "l3"} {
		if rapid.Bool().Draw(t, "lane"+id) {
			l := network.Lane{ID: id, Closed: rapid.IntRange(0, 5).Draw(t, "closed"+id) == 0}
			if rapid.Bool().Draw(t, "laneCost"+id) {
				l.ApplyCostDeclared(int64(rapid.SampledFrom([]int{0, 100, 200, 300}).Draw(t, "laneCents"+id)), now)
			}
			if rapid.Bool().Draw(t, "laneEm"+id) {
				l.ApplyEmissionDeclared(int64(rapid.IntRange(0, 900).Draw(t, "laneGrams"+id)), now)
			}
			w.Lanes[id] = l
		}
	}
	return w
}

func pbtNode(t *rapid.T, w *World, id string) {
	n := fc(id, rapid.SampledFrom([]string{"r1", "r2", ""}).Draw(t, "region"+id))
	n.Subtype = rapid.SampledFrom([]string{"SORTABLE", network.SubtypeMicro, network.SubtypeSubSameDay}).Draw(t, "subtype"+id)
	n.HandlingMinutes = rapid.IntRange(0, 180).Draw(t, "handling"+id)
	switch rapid.IntRange(0, 9).Draw(t, "health"+id) {
	case 0:
		n.Status = network.StatusSuspended
	case 1:
		n.ProfileRevision = 0
	case 2:
		n.Operator = "NETWORK"
	}
	w.Nodes[id] = n
	for i, owner := range []string{"", "s1", "s2"} {
		if rapid.IntRange(0, 5).Draw(t, fmt.Sprintf("listed%s%d", id, i)) == 0 {
			continue
		}
		l := network.Listing{ID: fmt.Sprintf("lst-%s-%d", id, i), CatalogItemID: "cat-1", NodeID: id, OwnerRef: owner,
			AvailableQty: rapid.IntRange(1, 6).Draw(t, fmt.Sprintf("qty%s%d", id, i)), Suppressed: rapid.IntRange(0, 9).Draw(t, fmt.Sprintf("supp%s%d", id, i)) == 0}
		w.Listings = append(w.Listings, l)
	}
	if rapid.IntRange(0, 2).Draw(t, "scorecard"+id) == 0 {
		w.Scorecards[id] = network.Scorecard{NodeID: id, Window: network.Window30d, Grade: rapid.SampledFrom([]string{"A", "B", "C", "D", "PROVISIONAL"}).Draw(t, "grade"+id)}
	}
}

func pbtDepartures(t *rapid.T, w *World) {
	n := 0
	add := func(origin, dest string, cutoff int) {
		n++
		cut := rapid.IntRange(cutoff, cutoff+10).Draw(t, fmt.Sprintf("cutoff%d", n))
		departs := cut + rapid.IntRange(0, 3).Draw(t, fmt.Sprintf("departs%d", n))
		d := dep(fmt.Sprintf("dep-%d", n), rapid.SampledFrom([]string{"l1", "l2", "l3", "lx"}).Draw(t, fmt.Sprintf("lane%d", n)), origin, dest,
			cut, departs, departs+rapid.IntRange(1, 10).Draw(t, fmt.Sprintf("travel%d", n)))
		d.Remaining = rapid.IntRange(0, 3).Draw(t, fmt.Sprintf("remaining%d", n)) + 1
		if rapid.IntRange(0, 9).Draw(t, fmt.Sprintf("full%d", n)) == 0 {
			d.Remaining = 0
		}
		d.Cancelled = rapid.IntRange(0, 9).Draw(t, fmt.Sprintf("cancelled%d", n)) == 0
		d.Scheduled = rapid.IntRange(0, 12).Draw(t, fmt.Sprintf("scheduled%d", n)) != 0
		w.Departures = append(w.Departures, d)
	}
	for id := range w.Nodes {
		if !strings.HasPrefix(id, "fc-") {
			continue
		}
		for range rapid.IntRange(1, 3).Draw(t, "pickups"+id) {
			add(id, rapid.SampledFrom([]string{"sc-1", "ds-1"}).Draw(t, "dest"+id), 1)
		}
	}
	for range rapid.IntRange(1, 3).Draw(t, "linehauls") {
		add("sc-1", "ds-1", 12)
	}
	slices.SortFunc(w.Departures, func(a, b network.Departure) int { return strings.Compare(a.ID, b.ID) })
	if rapid.IntRange(0, 3).Draw(t, "pressure") == 0 && len(w.Departures) > 0 {
		d := rapid.SampledFrom(w.Departures).Draw(t, "pressuredDeparture")
		w.Pressure = append(w.Pressure, network.Pressure{BookID: "bk-1", NodeID: d.Origin, PickupDepartureID: d.ID})
	}
}

func pbtWaves(t *rapid.T, w *World) {
	for i := range rapid.IntRange(1, 3).Draw(t, "waves") {
		start := rapid.IntRange(12, 50).Draw(t, fmt.Sprintf("wstart%d", i))
		wv := wave(fmt.Sprintf("w%d", i+1), rapid.IntRange(20, 60).Draw(t, fmt.Sprintf("induct%d", i)), start, start+rapid.IntRange(1, 6).Draw(t, fmt.Sprintf("wlen%d", i)))
		wv.Remaining = rapid.IntRange(1, 3).Draw(t, fmt.Sprintf("wrem%d", i))
		wv.Cancelled = rapid.IntRange(0, 9).Draw(t, fmt.Sprintf("wcancel%d", i)) == 0
		if rapid.Bool().Draw(t, fmt.Sprintf("wcost%d", i)) {
			wv.ApplyCostDeclared(int64(rapid.SampledFrom([]int{0, 100, 200}).Draw(t, fmt.Sprintf("wcents%d", i))), now)
		}
		if rapid.IntRange(0, 12).Draw(t, fmt.Sprintf("wother%d", i)) == 0 {
			wv.StationID = "ds-other"
		}
		w.Waves = append(w.Waves, wv)
	}
}

func pbtRequest(t *rapid.T, w World) Request {
	r := Request{
		Now:              now,
		Tier:             rapid.SampledFrom([]assignment.Tier{assignment.TierSameDay, assignment.TierNextDay, assignment.TierTwoDay, assignment.TierStandard, assignment.TierConsolidated}).Draw(t, "tier"),
		DeliverByLatest:  h(rapid.IntRange(24, 90).Draw(t, "deadlineH")),
		Lines:            []assignment.Line{{LineNo: 1, CatalogItemID: "cat-1", Quantity: rapid.IntRange(1, 4).Draw(t, "quantity")}},
		HoldLatestPickup: rapid.IntRange(0, 3).Draw(t, "hold") == 0,
		Policy: Policy{Version: rapid.IntRange(0, 3).Draw(t, "policyVersion"), CrossRegionSurchargeCents: int64(rapid.IntRange(0, 600).Draw(t, "surcharge")),
			MaxCostDeviationPercent: rapid.SampledFrom([]int{0, 0, 10, 50, 100}).Draw(t, "deviation")},
	}
	if rapid.IntRange(0, 3).Draw(t, "notBefore") == 0 {
		r.NotBefore = h(rapid.IntRange(0, 40).Draw(t, "notBeforeH"))
	}
	if rapid.Bool().Draw(t, "witness") {
		r.WitnessNodeID = rapid.SampledFrom(sortedKeys(w.Nodes)).Draw(t, "witnessNode")
	}
	for _, id := range sortedKeys(w.Nodes) {
		if rapid.IntRange(0, 9).Draw(t, "excl"+id) == 0 {
			r.Excluded = append(r.Excluded, assignment.ExcludedNode{NodeID: id, Reason: "REJECTED"})
		}
	}
	return r
}

type pbtKey struct{ node, pickup string }

func pbtKeys(opts []Option) []pbtKey {
	out := make([]pbtKey, 0, len(opts))
	for _, o := range opts {
		out = append(out, pbtKey{o.Candidate.NodeID, o.Candidate.PickupDepartureID})
	}
	return out
}

// TestSearchOptionsAreSoundProp: every option the search returns is acceptable to the aggregate
// (Queue takes it as a candidate for a group with that very promise), reaches a usable wave of the
// destination's station inside the promised window, sits on an eligible, non-excluded node whose listings
// cover every line, leaves a usable departure of that node after the node's handling time, and is released
// no earlier than now; a same-day search offers only same-day nodes, with no onward leg.
func TestSearchOptionsAreSoundProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := pbtWorld(t)
		r := pbtRequest(t, w)
		for _, o := range Search(w, r) {
			c := o.Candidate
			pbtCheckOption(t, w, r, o)
			in := assignment.New{ID: "asg-1", OrderID: "ord-1", GroupNo: 1, DestinationPostalPrefix: "30301", Lines: []assignment.Line{{LineNo: 1, CatalogItemID: "cat-1", Quantity: 1}},
				Promise: assignment.PromiseConstraint{PromiseID: "prm-1", Tier: r.Tier, DeliverByLatest: r.DeliverByLatest}}
			if _, _, err := assignment.Queue(in, &c, o.ReleaseAt, r.Now); err != nil {
				t.Fatalf("the aggregate refuses option %+v: %v", o, err)
			}
		}
	})
}

func pbtCheckOption(t *rapid.T, w World, r Request, o Option) {
	c := o.Candidate
	n := w.Nodes[c.NodeID]
	if !n.Eligible() || slices.ContainsFunc(r.Excluded, func(e assignment.ExcludedNode) bool { return e.NodeID == c.NodeID }) {
		t.Fatalf("option on ineligible or excluded node %+v", n)
	}
	if _, ok := ResolveLines(w, c.NodeID, r.Lines); !ok {
		t.Fatalf("node %s cannot ship every line", c.NodeID)
	}
	pbtCheckPickup(t, w, r, n, c)
	pbtCheckWave(t, w, r, c)
	if o.ReleaseAt.Before(r.Now) || len(c.Legs) > MaxDepartures-1 || c.Cost < 0 || c.EstimatedCostCents < 0 || c.SurchargeCents < 0 {
		t.Fatalf("release %s, legs %d, cost %d, estimate %d, surcharge %d", o.ReleaseAt, len(c.Legs), c.Cost, c.EstimatedCostCents, c.SurchargeCents)
	}
	if r.Tier == assignment.TierSameDay && (len(c.Legs) != 0 || (n.Subtype != network.SubtypeMicro && n.Subtype != network.SubtypeSubSameDay)) {
		t.Fatalf("same-day option on %s with legs %v", n.Subtype, c.Legs)
	}
}

func pbtCheckPickup(t *rapid.T, w World, r Request, n network.Node, c assignment.Candidate) {
	i := slices.IndexFunc(w.Departures, func(d network.Departure) bool { return d.ID == c.PickupDepartureID })
	if i < 0 || w.Departures[i].Origin != c.NodeID || !w.Departures[i].Usable() || w.Departures[i].CutoffAt.Before(r.Now.Add(time.Duration(n.HandlingMinutes)*time.Minute)) {
		t.Fatalf("pickup %s is not a usable departure of %s after its handling time", c.PickupDepartureID, c.NodeID)
	}
}

func pbtCheckWave(t *rapid.T, w World, r Request, c assignment.Candidate) {
	j := slices.IndexFunc(w.Waves, func(x network.Wave) bool { return x.ID == c.DeliveryWaveID })
	if j < 0 || w.Waves[j].StationID != w.Area.StationID || !w.Waves[j].Usable() || !w.Waves[j].WindowEnd.Equal(c.ETA) {
		t.Fatalf("wave %s is not a usable wave of station %s ending at the ETA", c.DeliveryWaveID, w.Area.StationID)
	}
	if c.ETA.After(r.DeliverByLatest) || (!r.NotBefore.IsZero() && c.ETA.Before(r.NotBefore)) {
		t.Fatalf("ETA %s outside [%s, %s]", c.ETA, r.NotBefore, r.DeliverByLatest)
	}
}

// pbtOrder is the documented comparator of ADR 0011 / 0014 / 0016 under the default policy: lowest
// effective cost, then (for a held group) the later pickup cutoff, then the lowest legacy score, the
// witness node, the lower node id, the lower pickup departure id.
func pbtOrder(r Request, a, b Option) int {
	ca, cb := a.Candidate, b.Candidate
	hold := 0
	if r.HoldLatestPickup {
		hold = cb.PickupCutoffAt.Compare(ca.PickupCutoffAt)
	}
	wit := 0
	switch {
	case ca.NodeID == r.WitnessNodeID && cb.NodeID != r.WitnessNodeID:
		wit = -1
	case ca.NodeID != r.WitnessNodeID && cb.NodeID == r.WitnessNodeID:
		wit = 1
	}
	return cmp.Or(cmp.Compare(ca.EffectiveCostCents(), cb.EffectiveCostCents()), hold, cmp.Compare(ca.Cost, cb.Cost), wit,
		strings.Compare(ca.NodeID, cb.NodeID), strings.Compare(ca.PickupDepartureID, cb.PickupDepartureID))
}

// TestSearchOrderingProp: under the default policy the options come best first by the documented
// comparator, each (node, pickup departure) pair appears once, and Best is the first option (or none when
// the set is empty). With a budget the same set comes back, ordered by budget tier first (within budget
// and in-region, within budget and cross-region, over budget) then by that comparator, and BudgetPreferred
// says exactly whether the first option differs from the pure cheapest one.
func TestSearchOrderingProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := pbtWorld(t)
		r := pbtRequest(t, w)
		pure := r
		pure.Policy.MaxCostDeviationPercent = 0
		opts := Search(w, pure)
		for i := 1; i < len(opts); i++ {
			if pbtOrder(pure, opts[i-1], opts[i]) >= 0 {
				t.Fatalf("options %d and %d are out of order or tied: %+v %+v", i-1, i, opts[i-1].Candidate, opts[i].Candidate)
			}
		}
		best, ok := Best(w, pure)
		if ok != (len(opts) > 0) || (ok && !reflect.DeepEqual(best, opts[0])) {
			t.Fatalf("Best = %+v %v, first option of %d", best, ok, len(opts))
		}
		pbtCheckBudget(t, w, r, opts)
	})
}

func pbtCheckBudget(t *rapid.T, w World, r Request, pure []Option) {
	ranked := Rank(w, r)
	if r.Policy.MaxCostDeviationPercent == 0 || len(pure) < 2 {
		if ranked.BudgetPreferred || len(ranked.Options) != len(pure) {
			t.Fatalf("no budget at work but BudgetPreferred=%v options=%d, want %d", ranked.BudgetPreferred, len(ranked.Options), len(pure))
		}
		return
	}
	if len(ranked.Options) != len(pure) || !slices.Equal(slices.Sorted(pbtKeyStrings(pure)), slices.Sorted(pbtKeyStrings(ranked.Options))) {
		t.Fatalf("the budget changed the set of options")
	}
	cheapest := pure[0].Candidate.EffectiveCostCents()
	budget := cheapest + cheapest*int64(r.Policy.MaxCostDeviationPercent)/100
	tier := func(o Option) int {
		switch {
		case o.Candidate.EffectiveCostCents() > budget:
			return 2
		case o.CrossRegion:
			return 1
		}
		return 0
	}
	for i := 1; i < len(ranked.Options); i++ {
		a, b := ranked.Options[i-1], ranked.Options[i]
		if tier(a) > tier(b) || (tier(a) == tier(b) && pbtOrder(r, a, b) >= 0) {
			t.Fatalf("budget ordering broken between %+v (tier %d) and %+v (tier %d)", a.Candidate, tier(a), b.Candidate, tier(b))
		}
	}
	if want := pbtKeys(pure[:1])[0] != pbtKeys(ranked.Options[:1])[0]; ranked.BudgetPreferred != want {
		t.Fatalf("BudgetPreferred = %v, want %v", ranked.BudgetPreferred, want)
	}
}

func pbtKeyStrings(opts []Option) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for _, k := range pbtKeys(opts) {
			if !yield(k.node + "/" + k.pickup) {
				return
			}
		}
	}
}

// TestSearchIsIndependentOfInputOrderProp: the result is a function of the content of the world, never of
// the order its departures, waves, listings and pressure rows were stored in.
func TestSearchIsIndependentOfInputOrderProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := pbtWorld(t)
		r := pbtRequest(t, w)
		want := Rank(w, r)
		rng := rand.New(rand.NewSource(int64(rapid.Int().Draw(t, "shuffleSeed"))))
		shuffled := w
		shuffled.Departures, shuffled.Waves = slices.Clone(w.Departures), slices.Clone(w.Waves)
		shuffled.Listings, shuffled.Pressure = slices.Clone(w.Listings), slices.Clone(w.Pressure)
		rng.Shuffle(len(shuffled.Departures), func(i, j int) {
			shuffled.Departures[i], shuffled.Departures[j] = shuffled.Departures[j], shuffled.Departures[i]
		})
		rng.Shuffle(len(shuffled.Waves), func(i, j int) { shuffled.Waves[i], shuffled.Waves[j] = shuffled.Waves[j], shuffled.Waves[i] })
		rng.Shuffle(len(shuffled.Listings), func(i, j int) {
			shuffled.Listings[i], shuffled.Listings[j] = shuffled.Listings[j], shuffled.Listings[i]
		})
		if got := Rank(shuffled, r); !reflect.DeepEqual(got, want) {
			t.Fatalf("the order of the stored rows changed the ranking:\nwant %+v\ngot  %+v", want, got)
		}
	})
}

// TestSearchExclusionAndDeadlineProp: excluding more nodes removes exactly their options and reorders
// nothing else (default policy); a later deadline never loses an option; a cross-region surcharge changes
// only the surcharge of cross-region options, by exactly that amount.
func TestSearchExclusionAndDeadlineProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := pbtWorld(t)
		r := pbtRequest(t, w)
		r.Policy.MaxCostDeviationPercent = 0
		base := Search(w, r)

		out := rapid.SampledFrom(sortedKeys(w.Nodes)).Draw(t, "excludeNode")
		more := r
		more.Excluded = append(slices.Clone(r.Excluded), assignment.ExcludedNode{NodeID: out, Reason: "REJECTED"})
		want := slices.DeleteFunc(slices.Clone(base), func(o Option) bool { return o.Candidate.NodeID == out })
		if got := Search(w, more); !reflect.DeepEqual(pbtKeys(got), pbtKeys(want)) {
			t.Fatalf("excluding %s: got %v, want %v", out, pbtKeys(got), pbtKeys(want))
		}

		later := r
		later.DeliverByLatest = r.DeliverByLatest.Add(time.Duration(rapid.IntRange(0, 30).Draw(t, "extraH")) * time.Hour)
		have := map[pbtKey]bool{}
		for _, k := range pbtKeys(Search(w, later)) {
			have[k] = true
		}
		for _, k := range pbtKeys(base) {
			if !have[k] {
				t.Fatalf("a later deadline lost the option %v", k)
			}
		}

		zero := r
		zero.Policy.CrossRegionSurchargeCents = 0
		plain := map[pbtKey]Option{}
		for _, o := range Search(w, zero) {
			plain[pbtKey{o.Candidate.NodeID, o.Candidate.PickupDepartureID}] = o
		}
		for _, o := range base {
			p := plain[pbtKey{o.Candidate.NodeID, o.Candidate.PickupDepartureID}]
			wantSurcharge := int64(0)
			if o.CrossRegion {
				wantSurcharge = r.Policy.CrossRegionSurchargeCents
			}
			if o.Candidate.SurchargeCents != wantSurcharge || o.Candidate.EstimatedCostCents != p.Candidate.EstimatedCostCents || o.CrossRegion != p.CrossRegion {
				t.Fatalf("surcharge of %v: %+v vs without policy %+v", o.Candidate.NodeID, o.Candidate, p.Candidate)
			}
		}
	})
}

// TestOwnerChoiceProp: the pick is a listing that covers the line in full; the operator's own stock wins
// whenever it covers; otherwise the covering seller with the most stock, ties to the lowest owner reference;
// no listing is picked exactly when none covers; the result never depends on the order of the listings.
func TestOwnerChoiceProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		qty := rapid.IntRange(1, 6).Draw(t, "quantity")
		n := rapid.IntRange(0, 6).Draw(t, "listings")
		var ls []network.Listing
		for i := range n {
			ls = append(ls, network.Listing{ID: fmt.Sprintf("lst-%d", i), CatalogItemID: "cat-1", NodeID: "fc-1",
				OwnerRef:     rapid.SampledFrom([]string{"", "s1", "s2", "s3"}).Draw(t, fmt.Sprintf("owner%d", i)),
				AvailableQty: rapid.IntRange(0, 8).Draw(t, fmt.Sprintf("avail%d", i)), Suppressed: rapid.IntRange(0, 4).Draw(t, fmt.Sprintf("supp%d", i)) == 0})
		}
		got, ok := OwnerChoice(qty, ls)
		covering := slices.DeleteFunc(slices.Clone(ls), func(l network.Listing) bool { return l.Suppressed || l.AvailableQty < qty })
		if ok != (len(covering) > 0) {
			t.Fatalf("picked=%v with %d covering listings", ok, len(covering))
		}
		if !ok {
			return
		}
		if got.Suppressed || got.AvailableQty < qty {
			t.Fatalf("picked a listing that does not cover %d: %+v", qty, got)
		}
		for _, l := range covering {
			if pbtOwnerBetter(l, got) {
				t.Fatalf("%+v beats the pick %+v", l, got)
			}
		}
		rev := slices.Clone(ls)
		slices.Reverse(rev)
		if again, _ := OwnerChoice(qty, rev); again != got {
			t.Fatalf("the order of the listings changed the pick: %+v vs %+v", got, again)
		}
	})
}

// pbtOwnerBetter reports whether l should be picked over p by the documented rule (never for l == p).
func pbtOwnerBetter(l, p network.Listing) bool {
	switch {
	case l.OwnerRef == "" && p.OwnerRef != "":
		return true
	case l.OwnerRef != "" && p.OwnerRef == "":
		return false
	case l.AvailableQty != p.AvailableQty:
		return l.AvailableQty > p.AvailableQty
	case l.OwnerRef != p.OwnerRef:
		return l.OwnerRef < p.OwnerRef
	}
	return l.ID < p.ID
}
