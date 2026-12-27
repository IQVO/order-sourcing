package network

import "time"

// Disruption is a row of DisruptionView: a span of time in which part of the
// network is expected to run late, as node-topology declared it (ADR 0027).
type Disruption struct {
	ID        string
	Revision  int
	NodeIDs   []string
	LaneIDs   []string
	RegionIDs []string
	StartsAt  time.Time
	EndsAt    time.Time
	// Ended is terminal: an ended disruption has no effect and no later
	// forecast revives it.
	Ended bool
}

// ApplyForecast stores a declared or revised forecast. A newer revision wins,
// so the events may arrive in any order; an ended row ignores every forecast.
func (d *Disruption) ApplyForecast(f Disruption) bool {
	if d.Ended || f.Revision <= d.Revision {
		return false
	}
	f.Ended = false
	*d = f
	return true
}

// ApplyEnded ends the disruption, also when no forecast was seen yet.
func (d *Disruption) ApplyEnded(revision int) bool {
	if d.Ended {
		return false
	}
	d.Ended, d.Revision = true, max(d.Revision, revision)
	return true
}
