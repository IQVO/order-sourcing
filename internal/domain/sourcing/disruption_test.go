package sourcing

import (
	"testing"
	"time"

	"github.com/claudioed/order-sourcing/internal/domain/network"
)

func TestDisrupted(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 10, 22, h, 0, 0, 0, time.UTC) }
	dep := func(id, lane, from, to string, departs, arrives int) network.Departure {
		return network.Departure{ID: id, LaneID: lane, Origin: from, Destination: to, CutoffAt: at(departs - 1), DepartsAt: at(departs), ArrivesAt: at(arrives)}
	}
	pickup := dep("pk", "lane-pk", "fc", "sc", 5, 7)
	onward := dep("lh", "lane-lh", "sc", "ds", 10, 12)
	node := network.Node{ID: "fc", RegionID: "r-fc", HandlingMinutes: 60}
	p := path{legs: []string{"lh"}, wave: network.Wave{WindowStart: at(15), WindowEnd: at(18)}}
	span := func(from, to int, x network.Disruption) network.Disruption {
		x.StartsAt, x.EndsAt = at(from), at(to)
		return x
	}
	nodes := func(id ...string) network.Disruption { return network.Disruption{NodeIDs: id} }
	lanes := func(id ...string) network.Disruption { return network.Disruption{LaneIDs: id} }
	regions := func(id ...string) network.Disruption { return network.Disruption{RegionIDs: id} }
	ended := span(0, 23, nodes("fc"))
	ended.Ended = true
	tests := map[string]struct {
		d    network.Disruption
		want bool
	}{
		"pickup node before handling":       {span(1, 2, nodes("fc")), false},
		"pickup node from handling start":   {span(2, 4, nodes("fc")), true},
		"span ends as the use starts":       {span(1, 3, nodes("fc")), false},
		"span starts as the use ends":       {span(5, 6, nodes("fc")), true},
		"pickup node after departure":       {span(6, 9, nodes("fc")), false},
		"pickup region":                     {span(4, 5, regions("r-fc")), true},
		"pickup lane in transit":            {span(6, 7, lanes("lane-pk")), true},
		"pickup lane after arrival":         {span(8, 9, lanes("lane-pk")), false},
		"sort node while dwelling":          {span(8, 9, nodes("sc")), true},
		"sort node region":                  {span(8, 9, regions("r-sc")), true},
		"onward lane":                       {span(11, 13, lanes("lane-lh")), true},
		"onward lane before departure":      {span(8, 9, lanes("lane-lh")), false},
		"station during the wave":           {span(17, 20, nodes("ds")), true},
		"destination area region":           {span(17, 20, regions("r-area")), true},
		"destination region before arrival": {span(2, 9, regions("r-area")), false},
		"another lane":                      {span(0, 23, lanes("lane-x")), false},
		"ended":                             {ended, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s := searcher{w: World{
				Nodes:       map[string]network.Node{"fc": node, "sc": {ID: "sc", RegionID: "r-sc"}},
				Area:        network.ServiceArea{StationID: "ds", RegionID: "r-area"},
				Disruptions: []network.Disruption{tc.d},
			}, byID: indexByID([]network.Departure{pickup, onward})}
			if got := s.disrupted(node, pickup, p); got != tc.want {
				t.Fatalf("disrupted = %v, want %v", got, tc.want)
			}
		})
	}
}

// Rank looks for disruptions only with the lever on, and then ranks the clear
// node first even though it sorts after the disrupted one by id.
func TestRankAvoidsDisruptionsOnlyWhenAsked(t *testing.T) {
	now := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return now.Add(time.Duration(h) * time.Hour) }
	w := World{
		Nodes: map[string]network.Node{}, Area: network.ServiceArea{StationID: "ds"},
		Waves:       []network.Wave{{ID: "w", StationID: "ds", InductCutoffAt: at(9), WindowStart: at(10), WindowEnd: at(12), Remaining: 1, Scheduled: true}},
		Disruptions: []network.Disruption{{NodeIDs: []string{"fc-a"}, StartsAt: now, EndsAt: at(24)}},
	}
	for _, id := range []string{"fc-a", "fc-b"} {
		w.Nodes[id] = network.Node{ID: id, Type: network.TypeFulfillmentCenter, Operator: network.OperatorVendor, Status: network.StatusActive, ProfileRevision: 1}
		w.Departures = append(w.Departures, network.Departure{ID: "pk-" + id, Origin: id, Destination: "ds", CutoffAt: at(2), DepartsAt: at(3), ArrivesAt: at(5), Remaining: 1, Scheduled: true})
	}
	for _, avoid := range []bool{false, true} {
		got := Rank(w, Request{Now: now, DeliverByLatest: at(48), Policy: Policy{AvoidDisrupted: avoid}}).Options
		want := "fc-a"
		if avoid {
			want = "fc-b"
		}
		if len(got) != 2 || got[0].Candidate.NodeID != want || got[1].Disrupted != avoid || got[0].Disrupted {
			t.Fatalf("avoid=%v: options = %+v", avoid, got)
		}
	}
}

// The budget stays relative to the cheapest candidate even when that one is
// disrupted and therefore ranks behind (ADR 0027).
func TestDisruptedOrderKeepsTheBudgetOverTheCheapest(t *testing.T) {
	opt := func(node string, cents int64, disrupted bool) Option {
		o := Option{Disrupted: disrupted}
		o.Candidate.NodeID, o.Candidate.EstimatedCostCents = node, cents
		return o
	}
	p := Policy{MaxCostDeviationPercent: 10, AvoidDisrupted: true}
	cmpOf := orderBy(Request{Policy: p}, p.tier(100))
	clear, hit, dear := opt("a", 110, false), opt("b", 100, true), opt("c", 500, false)
	if cmpOf(clear, hit) >= 0 || cmpOf(hit, dear) >= 0 {
		t.Fatal("want undisrupted within budget, then disrupted within budget, then over budget")
	}
}
