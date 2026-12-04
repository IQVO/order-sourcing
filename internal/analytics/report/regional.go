package report

import (
	"errors"
	"fmt"
	"time"
)

// The regional steering report (ADR 0020) and the KPI baseline on it (ADR
// 0021): one row per (bucket, destination region) plus one network row per
// bucket, over the sourcing decisions and the orders they complete.

// Bucket is the time bucket of the regional report: an ISO week (Monday 00:00
// UTC) or a UTC day.
type Bucket string

// The two buckets of GET /reports/regional-steering.
const (
	BucketWeek Bucket = "week"
	BucketDay  Bucket = "day"
)

// ErrInvalidBucket is the parameter error of an unknown `bucket` value.
var ErrInvalidBucket = errors.New("bucket must be week or day")

// ParseBucket reads the `bucket` query value; "" is the default, week.
func ParseBucket(raw string) (Bucket, error) {
	switch Bucket(raw) {
	case "", BucketWeek:
		return BucketWeek, nil
	case BucketDay:
		return BucketDay, nil
	}
	return "", fmt.Errorf("%w: %q", ErrInvalidBucket, raw)
}

// TrailingBuckets is how many buckets before one make its cost baseline.
func TrailingBuckets() int { return 4 }

// Start is the first instant (UTC) of the bucket holding t.
func (b Bucket) Start(t time.Time) time.Time {
	d := t.UTC().Truncate(day())
	if b == BucketWeek {
		back := (int(d.Weekday()) + 6) % 7 // Monday = 0
		return d.AddDate(0, 0, -back)
	}
	return d
}

// Add moves a bucket start by n buckets (negative goes back).
func (b Bucket) Add(start time.Time, n int) time.Time {
	if b == BucketWeek {
		return start.AddDate(0, 0, 7*n)
	}
	return start.AddDate(0, 0, n)
}

// RegionalWindow is the instant range the reader is asked for: whole buckets
// from TrailingBuckets before the first requested bucket to the end of the
// last, so every returned bucket is complete and has its baseline.
func RegionalWindow(rg Range, b Bucket) Range {
	return Range{
		From: b.Add(b.Start(rg.From), -TrailingBuckets()),
		To:   b.Add(b.Start(rg.To.Add(-time.Nanosecond)), 1),
	}
}

// RegionalMix is what the store counts per (bucket, destination region) over
// every decision (release) of the window. Region "" = unknown.
type RegionalMix struct {
	Bucket         time.Time
	Region         string
	Releases       int
	InRegion       int
	OutOfRegion    int
	UnknownRegion  int
	PolicyVersions []int
}

// RegionalCost is what the store sums per (bucket, region, in-region outcome)
// over the LAST decision of each assignment with a complete estimate (ADR
// 0013). InRegion nil = unknown outcome.
type RegionalCost struct {
	Bucket    time.Time
	Region    string
	InRegion  *bool
	CostCents int64
	Units     int
}

// RegionalOrders is what the store counts per (bucket of the order's first
// decision, destination region of that decision) over the orders whose every
// group has a decision: those orders and the ones released from one node.
type RegionalOrders struct {
	Bucket     time.Time
	Region     string
	Sourced    int
	SingleNode int
}

// BucketCount is a count per bucket (unsourceable orders: a declaration has no
// region).
type BucketCount struct {
	Bucket time.Time
	N      int
}

// RegionalFacts is everything the four reader methods answered for one window.
type RegionalFacts struct {
	Mix          []RegionalMix
	Cost         []RegionalCost
	Orders       []RegionalOrders
	Unsourceable []BucketCount
}

// OrderComplete reports whether every group of an order has a decision: the
// assignments with a decision reach the groups queued (an order with no queued
// row projected counts as complete).
func OrderComplete(decided, queued int) bool { return decided >= 1 && decided >= queued }

// IsSingleNode reports whether an order is released whole from one node: its
// last decisions name exactly one distinct node (a follower of a merged release
// carries its carrier's node, ADR 0015).
func IsSingleNode(distinctNodes int) bool { return distinctNodes == 1 }

// FastNodeHitRate is null until F27 and F32 ship the tier and node subtype
// the decision fact lacks (ADR 0021).
func FastNodeHitRate(RegionalRow) *float64 { return nil }
