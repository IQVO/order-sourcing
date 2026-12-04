package reportshttp_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/order-sourcing/internal/adapters/inbound/reportshttp"
	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

func (f *fakeReader) record(r report.Range, b report.Bucket) {
	f.askedWin, f.askedBucket = r, b
}

func (f *fakeReader) RegionalMix(_ context.Context, r report.Range, b report.Bucket) ([]report.RegionalMix, error) {
	f.record(r, b)
	return f.regional.Mix, f.err
}

func (f *fakeReader) RegionalCost(_ context.Context, r report.Range, b report.Bucket) ([]report.RegionalCost, error) {
	f.record(r, b)
	return f.regional.Cost, nil
}

func (f *fakeReader) RegionalOrders(_ context.Context, r report.Range, b report.Bucket) ([]report.RegionalOrders, error) {
	f.record(r, b)
	return f.regional.Orders, nil
}

func (f *fakeReader) UnsourceableOrders(_ context.Context, r report.Range, b report.Bucket) ([]report.BucketCount, error) {
	f.record(r, b)
	return f.regional.Unsourceable, nil
}

var week = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC) // Monday

func TestRegionalSteeringReport(t *testing.T) {
	inRegion := true
	r := &fakeReader{regional: report.RegionalFacts{
		Mix:          []report.RegionalMix{{Bucket: week, Region: "south", Releases: 4, InRegion: 3, OutOfRegion: 1, PolicyVersions: []int{2}}},
		Cost:         []report.RegionalCost{{Bucket: week, Region: "south", InRegion: &inRegion, CostCents: 300, Units: 3}},
		Orders:       []report.RegionalOrders{{Bucket: week, Region: "south", Sourced: 2, SingleNode: 1}},
		Unsourceable: []report.BucketCount{{Bucket: week, N: 1}},
	}}
	targets, err := report.ParseTargets("south=9000", "")
	if err != nil {
		t.Fatal(err)
	}
	code, ct, body := serve(t, &reportshttp.Server{Reader: r, Targets: targets}, http.MethodGet, "/reports/regional-steering?from=2026-11-02&to=2026-11-08")
	if code != http.StatusOK || ct != "application/json" {
		t.Fatalf("status %d content-type %s", code, ct)
	}
	if body["from"] != "2026-11-02" || body["to"] != "2026-11-08" || body["bucket"] != "week" {
		t.Fatalf("header = %v", body)
	}
	rows := body["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows = %v", rows)
	}
	net := rows[0].(map[string]any)
	if net["bucket"] != "2026-11-02" || net["destinationRegionId"] != nil || net["targetShare"] != nil || net["unsourceableOrders"] != 1.0 {
		t.Fatalf("network row = %v", net)
	}
	south := rows[1].(map[string]any)
	want := map[string]any{
		"bucket": "2026-11-02", "destinationRegionId": "south", "releases": 4.0, "inRegionReleases": 3.0, "crossRegionReleases": 1.0,
		"unknownRegionReleases": 0.0, "inRegionShare": 0.75, "targetShare": 0.9, "gapPoints": 15.0, "costPerUnitCents": 100.0,
		"inRegionCostPerUnitCents": 100.0, "crossRegionCostPerUnitCents": nil, "inRegionPremiumCentsPerUnit": nil, "policyVersions": []any{2.0},
		"ordersSourced": 2.0, "singleNodeOrders": 1.0, "singleNodeOrderShare": 0.5, "unsourceableOrders": nil,
		"trailing4wCostPerUnitCents": nil, "costVsTrailingPercent": nil, "fastNodeHitRate": nil,
	}
	if !floatsClose(south, want) {
		t.Fatalf("south row = %v\nwant %v", south, want)
	}
}

// The reader is asked for whole buckets and the 4 buckets before the first one
// (the trailing cost baseline, ADR 0021).
func TestRegionalSteeringAsksTheWholeWindow(t *testing.T) {
	r := &fakeReader{}
	serve(t, &reportshttp.Server{Reader: r}, http.MethodGet, "/reports/regional-steering?from=2026-11-04&to=2026-11-08")
	if !r.askedWin.From.Equal(week.AddDate(0, 0, -28)) || !r.askedWin.To.Equal(week.AddDate(0, 0, 7)) || r.askedBucket != report.BucketWeek {
		t.Fatalf("reader asked %v bucket %q", r.askedWin, r.askedBucket)
	}
}

// floatsClose compares row maps; the JSON floats are exact for these fixtures except costs.
func floatsClose(got, want map[string]any) bool { return reflect.DeepEqual(got, want) }

func TestRegionalSteeringDayBucketAndDefaultsToWeek(t *testing.T) {
	r := &fakeReader{}
	_, _, body := serve(t, &reportshttp.Server{Reader: r}, http.MethodGet, "/reports/regional-steering?bucket=day&from=2026-11-03&to=2026-11-03")
	if r.askedBucket != report.BucketDay || body["bucket"] != "day" || !reflect.DeepEqual(body["rows"], []any{}) {
		t.Fatalf("bucket %q body %v", r.askedBucket, body)
	}
	serve(t, &reportshttp.Server{Reader: r}, http.MethodGet, "/reports/regional-steering")
	if r.askedBucket != report.BucketWeek {
		t.Fatalf("default bucket = %q", r.askedBucket)
	}
}

func TestRegionalSteeringLegacyNoTargetsMeansNullTargetShare(t *testing.T) {
	r := &fakeReader{regional: report.RegionalFacts{Mix: []report.RegionalMix{{Bucket: week, Region: "south", Releases: 1, InRegion: 1}}}}
	_, _, body := serve(t, &reportshttp.Server{Reader: r}, http.MethodGet, "/reports/regional-steering?from=2026-11-02&to=2026-11-08")
	for _, row := range body["rows"].([]any) {
		m := row.(map[string]any)
		if m["targetShare"] != nil || m["gapPoints"] != nil {
			t.Fatalf("no targets configured: %v", m)
		}
	}
}

func TestRegionalSteeringBadParametersAre400(t *testing.T) {
	for _, q := range []string{"bucket=month", "from=nope", "from=2026-11-09&to=2026-11-01"} {
		code, ct, body := serve(t, &reportshttp.Server{Reader: &fakeReader{}}, http.MethodGet, "/reports/regional-steering?"+q)
		if code != http.StatusBadRequest || ct != "application/problem+json" || !strings.HasSuffix(body["type"].(string), "invalid-report-range") {
			t.Errorf("%s: %d %s %v", q, code, ct, body)
		}
	}
}

func TestRegionalSteeringStoreFailureIsAProblem(t *testing.T) {
	code, ct, body := serve(t, &reportshttp.Server{Reader: &fakeReader{err: errors.New("boom")}}, http.MethodGet, "/reports/regional-steering")
	if code != http.StatusInternalServerError || ct != "application/problem+json" || strings.Contains(body["detail"].(string), "boom") {
		t.Fatalf("%d %s %v", code, ct, body)
	}
}
