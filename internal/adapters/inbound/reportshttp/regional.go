package reportshttp

import (
	"context"
	"net/http"

	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

// GET /reports/regional-steering (ADR 0020, ADR 0021): per bucket and
// destination region the in-region share against its target, the cost per
// unit, the in-region premium and the single-node order share, plus one
// network row per bucket (destinationRegionId null).

type regionalRowBody struct {
	Bucket                 string   `json:"bucket"`
	DestinationRegionID    *string  `json:"destinationRegionId"`
	Releases               int      `json:"releases"`
	InRegionReleases       int      `json:"inRegionReleases"`
	CrossRegionReleases    int      `json:"crossRegionReleases"`
	UnknownRegionReleases  int      `json:"unknownRegionReleases"`
	InRegionShare          *float64 `json:"inRegionShare"`
	TargetShare            *float64 `json:"targetShare"`
	GapPoints              *float64 `json:"gapPoints"`
	CostPerUnitCents       *float64 `json:"costPerUnitCents"`
	InRegionCostPerUnit    *float64 `json:"inRegionCostPerUnitCents"`
	CrossRegionCostPerUnit *float64 `json:"crossRegionCostPerUnitCents"`
	InRegionPremium        *float64 `json:"inRegionPremiumCentsPerUnit"`
	PolicyVersions         []int    `json:"policyVersions"`
	OrdersSourced          int      `json:"ordersSourced"`
	SingleNodeOrders       int      `json:"singleNodeOrders"`
	SingleNodeOrderShare   *float64 `json:"singleNodeOrderShare"`
	UnsourceableOrders     *int     `json:"unsourceableOrders"`
	Trailing4wCostPerUnit  *float64 `json:"trailing4wCostPerUnitCents"`
	CostVsTrailingPercent  *float64 `json:"costVsTrailingPercent"`
	FastNodeHitRate        *float64 `json:"fastNodeHitRate"`
}

type regionalReportBody struct {
	From   string            `json:"from"`
	To     string            `json:"to"`
	Bucket string            `json:"bucket"`
	Rows   []regionalRowBody `json:"rows"`
}

func regionalBody(rg report.Range, b report.Bucket, rows []report.RegionalRow) regionalReportBody {
	out := regionalReportBody{From: rg.FirstDay(), To: rg.LastDay(), Bucket: string(b), Rows: make([]regionalRowBody, 0, len(rows))}
	for _, r := range rows {
		var region *string
		if !r.Network {
			region = &r.Region
		}
		out.Rows = append(out.Rows, regionalRowBody{
			Bucket: report.FormatDay(r.Bucket), DestinationRegionID: region,
			Releases: r.Releases, InRegionReleases: r.InRegionReleases, CrossRegionReleases: r.CrossRegionReleases, UnknownRegionReleases: r.UnknownRegionReleases,
			InRegionShare: r.InRegionShare, TargetShare: r.TargetShare, GapPoints: r.GapPoints,
			CostPerUnitCents: r.CostPerUnit, InRegionCostPerUnit: r.InRegionCostPerUnit, CrossRegionCostPerUnit: r.CrossRegionCostPerUnit,
			InRegionPremium: r.InRegionPremium, PolicyVersions: r.PolicyVersions,
			OrdersSourced: r.OrdersSourced, SingleNodeOrders: r.SingleNodeOrders, SingleNodeOrderShare: r.SingleNodeShare,
			UnsourceableOrders: r.UnsourceableOrders, Trailing4wCostPerUnit: r.TrailingCostPerUnit,
			CostVsTrailingPercent: r.CostVsTrailingPercent, FastNodeHitRate: report.FastNodeHitRate(r),
		})
	}
	return out
}

// regionalFacts asks the reader the four regional questions for one window.
func (s *Server) regionalFacts(ctx context.Context, win report.Range, b report.Bucket) (report.RegionalFacts, error) {
	var f report.RegionalFacts
	var err error
	if f.Mix, err = s.Reader.RegionalMix(ctx, win, b); err != nil {
		return f, err
	}
	if f.Cost, err = s.Reader.RegionalCost(ctx, win, b); err != nil {
		return f, err
	}
	if f.Orders, err = s.Reader.RegionalOrders(ctx, win, b); err != nil {
		return f, err
	}
	f.Unsourceable, err = s.Reader.UnsourceableOrders(ctx, win, b)
	return f, err
}

func (s *Server) handleRegionalSteering(w http.ResponseWriter, r *http.Request) {
	rg, ok := s.parseRange(w, r)
	if !ok {
		return
	}
	b, err := report.ParseBucket(r.URL.Query().Get("bucket"))
	if err != nil {
		writeProblem(w, r, invalidRange, err.Error())
		return
	}
	facts, err := s.regionalFacts(r.Context(), report.RegionalWindow(rg, b), b)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, regionalBody(rg, b, report.Regional(facts, rg, b, s.Targets)))
}
