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
// from the one holding rg.From to the one holding the last instant of rg, so
// every returned bucket is complete.
func RegionalWindow(rg Range, b Bucket) Range {
	return Range{From: b.Start(rg.From), To: b.Add(b.Start(rg.To.Add(-time.Nanosecond)), 1)}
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

// RegionalFacts is everything the two reader methods answered for one window.
type RegionalFacts struct {
	Mix  []RegionalMix
	Cost []RegionalCost
}
