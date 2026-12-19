package network

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Replay properties of the declaration rows of NetworkGraphView and AvailabilityView (ADR 0003, ADR
// 0011, ADR 0012, ADR 0017): every declaration carries its instant, the latest instant wins whatever the
// arrival order, a replay changes nothing, and the static facts (LaneOpened, DeliveryWaveScheduled)
// never erase a declaration that arrived before them.

// pbtDecl is one declaration: a value and its instant (distinct instants per run).
type pbtDecl struct {
	value int64
	at    time.Time
}

func pbtDecls(t *rapid.T, label string) []pbtDecl {
	mins := rapid.SliceOfNDistinct(rapid.IntRange(0, 500), 1, 6, func(i int) int { return i }).Draw(t, label+"Minutes")
	out := make([]pbtDecl, len(mins))
	for i, m := range mins {
		out[i] = pbtDecl{value: int64(rapid.IntRange(0, 900).Draw(t, label+"Value")), at: pbtBase.Add(time.Duration(m) * time.Minute)}
	}
	return out
}

// pbtLatest is the reference oracle: the declaration with the latest instant (a plain scan).
func pbtLatest(in []pbtDecl) pbtDecl {
	best := in[0]
	for _, d := range in[1:] {
		if d.at.After(best.at) {
			best = d
		}
	}
	return best
}

// pbtReplay applies the declarations in order through apply and checks the returned flag: a
// declaration is stored exactly when it is not older than what the row holds.
func pbtReplay(t *rapid.T, name string, in []pbtDecl, apply func(int64, time.Time) bool) {
	var held time.Time
	for _, d := range in {
		want := !d.at.Before(held)
		if got := apply(d.value, d.at); got != want {
			t.Fatalf("%s at %s over %s: stored=%v, want %v", name, d.at, held, got, want)
		}
		if want {
			held = d.at
		}
	}
}

// TestDeclarationsLatestInstantWinsProp: lane and wave cost and emission declarations, and listing
// availability, end on the value of the latest instant in any arrival order (the reference oracle),
// mark the row declared, and a replay of the latest one stores the same value again (idempotent).
func TestDeclarationsLatestInstantWinsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		costs, emissions, qty := pbtDecls(t, "cost"), pbtDecls(t, "emission"), pbtDecls(t, "qty")
		pbtLaneAndWave(t, costs, emissions)
		pbtListing(t, qty)
	})
}

func pbtLaneAndWave(t *rapid.T, costs, emissions []pbtDecl) {
	var lane Lane
	var wave Wave
	pbtReplay(t, "lane cost", pbtShuffled(t, costs), lane.ApplyCostDeclared)
	pbtReplay(t, "lane emission", pbtShuffled(t, emissions), lane.ApplyEmissionDeclared)
	pbtReplay(t, "wave cost", pbtShuffled(t, costs), wave.ApplyCostDeclared)
	pbtReplay(t, "wave emission", pbtShuffled(t, emissions), wave.ApplyEmissionDeclared)
	c, e := pbtLatest(costs), pbtLatest(emissions)
	wantLane := Lane{CostPerUnitCents: c.value, CostDeclaredAt: c.at, EmissionPerUnitG: e.value, EmissionDeclaredAt: e.at}
	wantWave := Wave{CostPerStopCents: c.value, CostDeclaredAt: c.at, EmissionPerStopG: e.value, EmissionDeclaredAt: e.at}
	if lane != wantLane || wave != wantWave {
		t.Fatalf("lane = %+v, wave = %+v, want cost %+v emission %+v", lane, wave, c, e)
	}
	if !lane.CostDeclared() || !lane.EmissionDeclared() || !wave.CostDeclared() || !wave.EmissionDeclared() {
		t.Fatalf("a row that received a declaration reports it undeclared: %+v %+v", lane, wave)
	}
	before := lane
	if !lane.ApplyCostDeclared(c.value, c.at) || lane != before {
		t.Fatalf("a replay of the latest declaration changed the lane: %+v -> %+v", before, lane)
	}
}

func pbtListing(t *rapid.T, qty []pbtDecl) {
	var listing Listing
	pbtReplay(t, "availability", pbtShuffled(t, qty), func(v int64, at time.Time) bool { return listing.ApplyAvailability(int(v), at) })
	q := pbtLatest(qty)
	if listing.AvailableQty != int(q.value) || !listing.AsOf.Equal(q.at) {
		t.Fatalf("listing = %+v, want %+v", listing, q)
	}
	before := listing
	if !listing.ApplyAvailability(int(q.value), q.at) || listing != before {
		t.Fatalf("a replay of the latest availability changed the listing: %+v -> %+v", before, listing)
	}
}

// TestStaticFactsKeepEarlierDeclarationsProp: LaneOpened and DeliveryWaveScheduled may arrive before or
// after the declarations and the closing/cancellation; both orders end in the same row, which holds
// the opened facts and every declaration.
func TestStaticFactsKeepEarlierDeclarationsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cost, emission := pbtLatest(pbtDecls(t, "cost")), pbtLatest(pbtDecls(t, "emission"))
		closed := rapid.Bool().Draw(t, "closed")
		opened := Lane{ID: "lane-1", Origin: "fc-a", Destination: "sc-1", Mode: rapid.SampledFrom([]string{"ROAD", "AIR"}).Draw(t, "mode")}
		declare := func(l *Lane) {
			l.ApplyCostDeclared(cost.value, cost.at)
			l.ApplyEmissionDeclared(emission.value, emission.at)
			if closed {
				l.Closed = true
			}
		}
		var first, last Lane
		declare(&first)
		first.ApplyOpened(opened)
		last.ApplyOpened(opened)
		declare(&last)
		want := opened
		want.Closed, want.CostPerUnitCents, want.CostDeclaredAt, want.EmissionPerUnitG, want.EmissionDeclaredAt = closed, cost.value, cost.at, emission.value, emission.at
		if first != want || last != want {
			t.Fatalf("lane: declared first %+v, opened first %+v, want %+v", first, last, want)
		}
		capacity := rapid.IntRange(1, 50).Draw(t, "capacity")
		sched := Wave{ID: "w1", StationID: "ds-1", Capacity: capacity}
		var w1, w2 Wave
		w1.ApplyEmissionDeclared(emission.value, emission.at)
		w1.ApplyCostDeclared(cost.value, cost.at)
		w1.ApplySchedule(sched)
		w2.ApplySchedule(sched)
		w2.ApplyCostDeclared(cost.value, cost.at)
		w2.ApplyEmissionDeclared(emission.value, emission.at)
		if w1 != w2 || w1.EmissionPerStopG != emission.value || w1.CostPerStopCents != cost.value || w1.Remaining != capacity || !w1.Scheduled {
			t.Fatalf("wave: declared first %+v, scheduled first %+v", w1, w2)
		}
	})
}

// TestNewerRowsProp: a service area replaces the stored row exactly when its version is higher, and a
// scorecard exactly when it was computed no earlier (a recomputation at the same instant is taken).
func TestNewerRowsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		v1, v2 := rapid.IntRange(0, 9).Draw(t, "v1"), rapid.IntRange(0, 9).Draw(t, "v2")
		if got := (ServiceArea{Version: v1}).Newer(ServiceArea{Version: v2}); got != (v1 > v2) {
			t.Fatalf("ServiceArea v%d newer than v%d = %v", v1, v2, got)
		}
		m1, m2 := rapid.IntRange(0, 9).Draw(t, "m1"), rapid.IntRange(0, 9).Draw(t, "m2")
		a, b := Scorecard{ComputedAt: pbtBase.Add(time.Duration(m1) * time.Minute)}, Scorecard{ComputedAt: pbtBase.Add(time.Duration(m2) * time.Minute)}
		if got := a.Newer(b); got != (m1 >= m2) {
			t.Fatalf("Scorecard at +%dm newer than +%dm = %v", m1, m2, got)
		}
	})
}
