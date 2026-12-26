package sourcing

import (
	"slices"
	"time"

	"github.com/claudioed/order-sourcing/internal/domain/network"
)

// disrupted reports whether a path uses a lane, a node or a region while a
// disruption of it is in force (ADR 0027). Each element is matched over the
// time the path uses it: the pickup node from the start of handling to the
// departure, a lane from departure to arrival, a sort node from arrival to the
// onward departure and the delivery station from arrival to the end of the wave.
func (s searcher) disrupted(n network.Node, pickup network.Departure, p path) bool {
	handling := time.Duration(n.HandlingMinutes) * time.Minute
	if s.nodeHit(n.ID, pickup.CutoffAt.Add(-handling), pickup.DepartsAt) {
		return true
	}
	d := pickup
	for _, id := range p.legs {
		next := s.byID[id]
		if s.laneHit(d) || s.nodeHit(next.Origin, d.ArrivesAt, next.DepartsAt) {
			return true
		}
		d = next
	}
	return s.laneHit(d) || s.nodeHit(s.w.Area.StationID, d.ArrivesAt, p.wave.WindowEnd) ||
		s.hit(d.ArrivesAt, p.wave.WindowEnd, func(x network.Disruption) bool { return slices.Contains(x.RegionIDs, s.w.Area.RegionID) })
}

func (s searcher) laneHit(d network.Departure) bool {
	return s.hit(d.DepartsAt, d.ArrivesAt, func(x network.Disruption) bool { return slices.Contains(x.LaneIDs, d.LaneID) })
}

// nodeHit matches the node itself and the region it belongs to.
func (s searcher) nodeHit(id string, from, to time.Time) bool {
	region := s.w.Nodes[id].RegionID
	return s.hit(from, to, func(x network.Disruption) bool {
		return slices.Contains(x.NodeIDs, id) || (region != "" && slices.Contains(x.RegionIDs, region))
	})
}

// hit reports whether a disruption that covers the element is in force at some
// instant of [from, to]. The span is [startsAt, endsAt).
func (s searcher) hit(from, to time.Time, covers func(network.Disruption) bool) bool {
	return slices.ContainsFunc(s.w.Disruptions, func(x network.Disruption) bool {
		return !x.Ended && from.Before(x.EndsAt) && !to.Before(x.StartsAt) && covers(x)
	})
}

func indexByID(deps []network.Departure) map[string]network.Departure {
	out := make(map[string]network.Departure, len(deps))
	for _, d := range deps {
		out[d.ID] = d
	}
	return out
}
