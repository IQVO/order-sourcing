package network

import (
	"math/rand"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var pbtBase = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

func pbtShuffled[T any](t *rapid.T, in []T) []T {
	out := slices.Clone(in)
	rng := rand.New(rand.NewSource(int64(rapid.Int().Draw(t, "shuffle"))))
	rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// TestProfileAndStatusAreOrderIndependentProp: the read models are fed by independent topics that
// arrive in any order (ADR 0003): applying the same node profile revisions, or the same
// ACTIVE/SUSPENDED status events with distinct instants, in any order ends in the same row, the one of the highest
// revision / the latest instant; a replay of any of them changes nothing.
func TestProfileAndStatusAreOrderIndependentProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		pbtProfiles(t)
		pbtStatuses(t)
	})
}

type pbtProf struct{ rev, handling, dwell int }

func pbtProfiles(t *rapid.T) {
	revs := rapid.SliceOfNDistinct(rapid.IntRange(1, 20), 1, 6, func(i int) int { return i }).Draw(t, "revisions")
	var profiles []pbtProf
	for _, r := range revs {
		profiles = append(profiles, pbtProf{r, rapid.IntRange(0, 300).Draw(t, "handling"), rapid.IntRange(0, 90).Draw(t, "dwell")})
	}
	apply := func(order []pbtProf) Node {
		var n Node
		for _, p := range order {
			n.ApplyProfile(p.rev, p.handling, p.dwell)
		}
		return n
	}
	want, got := apply(profiles), apply(pbtShuffled(t, profiles))
	top := slices.MaxFunc(profiles, func(a, b pbtProf) int { return a.rev - b.rev })
	if got != want || got.ProfileRevision != top.rev || got.HandlingMinutes != top.handling || got.SortDwellMinutes != top.dwell {
		t.Fatalf("profiles in another order: %+v vs %+v (top %+v)", got, want, top)
	}
	if again := apply(append(pbtShuffled(t, profiles), profiles...)); again != want {
		t.Fatalf("a replay changed the row: %+v vs %+v", again, want)
	}
	// a second profile of the same revision is not newer: the first one stays
	same := want
	if same.ApplyProfile(top.rev, top.handling+1, top.dwell+1) || same != want {
		t.Fatalf("a profile of the stored revision replaced the row: %+v vs %+v", same, want)
	}
}

type pbtStat struct {
	status string
	at     time.Time
}

func pbtStatuses(t *rapid.T) {
	var statuses []pbtStat
	for _, m := range rapid.SliceOfNDistinct(rapid.IntRange(1, 200), 1, 6, func(i int) int { return i }).Draw(t, "minutes") {
		statuses = append(statuses, pbtStat{rapid.SampledFrom([]string{StatusActive, StatusSuspended}).Draw(t, "status"), pbtBase.Add(time.Duration(m) * time.Minute)})
	}
	var n Node
	for _, s := range pbtShuffled(t, statuses) {
		n.ApplyStatus(s.status, s.at)
	}
	latest := slices.MaxFunc(statuses, func(a, b pbtStat) int { return a.at.Compare(b.at) })
	if n.Status != latest.status || !n.StatusAt.Equal(latest.at) {
		t.Fatalf("statuses in another order ended on %s@%s, latest is %s@%s", n.Status, n.StatusAt, latest.status, latest.at)
	}
}

// TestRetiredIsFinalProp: once a node is RETIRED no later status event moves it, and nothing but a
// newer instant moves an earlier status.
func TestRetiredIsFinalProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := Node{Status: StatusActive, StatusAt: pbtBase}
		at := pbtBase.Add(time.Duration(rapid.IntRange(1, 100).Draw(t, "retiredAfter")) * time.Minute)
		if !n.ApplyStatus(StatusRetired, at) {
			t.Fatalf("a newer RETIRED was refused")
		}
		later := at.Add(time.Duration(rapid.IntRange(-50, 500).Draw(t, "dt")) * time.Minute)
		if n.ApplyStatus(rapid.SampledFrom([]string{StatusActive, StatusSuspended, StatusProposed}).Draw(t, "next"), later) || n.Status != StatusRetired {
			t.Fatalf("RETIRED moved to %s", n.Status)
		}
		if old := (Node{Status: StatusSuspended, StatusAt: at}); old.ApplyStatus(StatusActive, at.Add(-time.Minute)) {
			t.Fatalf("an older status event replaced a newer one")
		}
	})
}

// TestRetiredIsOrderIndependentProp: RETIRED is final (ADR 0003), so a RETIRED event ends the row as RETIRED
// in every arrival order, also when it is older than an ACTIVE/SUSPENDED event that arrived first, and
// the row is the same whatever the order (the earliest RETIRED instant is kept).
func TestRetiredIsOrderIndependentProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var events []pbtStat
		for _, m := range rapid.SliceOfNDistinct(rapid.IntRange(1, 200), 2, 6, func(i int) int { return i }).Draw(t, "minutes") {
			events = append(events, pbtStat{rapid.SampledFrom([]string{StatusActive, StatusSuspended, StatusRetired}).Draw(t, "status"), pbtBase.Add(time.Duration(m) * time.Minute)})
		}
		apply := func(in []pbtStat) Node {
			var n Node
			for _, s := range in {
				n.ApplyStatus(s.status, s.at)
			}
			return n
		}
		want := apply(events)
		if got := apply(pbtShuffled(t, events)); got != want {
			t.Fatalf("statuses in another order ended on %+v, want %+v", got, want)
		}
		var firstRetired *pbtStat
		for i, e := range events {
			if e.status == StatusRetired && (firstRetired == nil || e.at.Before(firstRetired.at)) {
				firstRetired = &events[i]
			}
		}
		if firstRetired != nil && (want.Status != StatusRetired || !want.StatusAt.Equal(firstRetired.at)) {
			t.Fatalf("a RETIRED event did not win: %+v, earliest RETIRED %+v", want, *firstRetired)
		}
	})
}

// TestScheduleAndCapacityCommuteProp: a departure's or wave's schedule and capacity events arrive in any
// order and end in the same remaining capacity; a cancelled row stays cancelled when its schedule arrives;
// a wave's declared cost survives a schedule that arrives after it.
func TestScheduleAndCapacityCommuteProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		capacity := rapid.IntRange(1, 50).Draw(t, "capacity")
		remaining := rapid.IntRange(0, capacity).Draw(t, "remaining")
		cancelled := rapid.Bool().Draw(t, "cancelled")
		sched := Departure{ID: "dep-1", Capacity: capacity}
		viaScheduleFirst := Departure{Cancelled: cancelled}
		viaScheduleFirst.ApplySchedule(sched)
		viaScheduleFirst.ApplyCapacity(remaining)
		viaCapacityFirst := Departure{Cancelled: cancelled}
		viaCapacityFirst.ApplyCapacity(remaining)
		viaCapacityFirst.ApplySchedule(sched)
		if viaScheduleFirst != viaCapacityFirst || viaScheduleFirst.Remaining != remaining || !viaScheduleFirst.Scheduled || viaScheduleFirst.Cancelled != cancelled {
			t.Fatalf("departure: %+v vs %+v", viaScheduleFirst, viaCapacityFirst)
		}
		var bare Departure
		bare.ApplySchedule(sched)
		if bare.Remaining != capacity {
			t.Fatalf("a schedule without a capacity event must offer the whole capacity: %+v", bare)
		}
		cents := int64(rapid.IntRange(0, 900).Draw(t, "cents"))
		w1 := Wave{}
		w1.ApplyCostDeclared(cents, pbtBase)
		w1.ApplySchedule(Wave{ID: "w1", Capacity: capacity})
		w1.ApplyCapacity(remaining)
		w2 := Wave{}
		w2.ApplyCapacity(remaining)
		w2.ApplySchedule(Wave{ID: "w1", Capacity: capacity})
		w2.ApplyCostDeclared(cents, pbtBase)
		if w1 != w2 || !w1.CostDeclared() || w1.CostPerStopCents != cents || w1.Remaining != remaining {
			t.Fatalf("wave: %+v vs %+v", w1, w2)
		}
	})
}
