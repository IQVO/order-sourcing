package policy

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// pbtInRange is the documented range of every lever of a policy document.
func pbtInRange(in Input) bool {
	return in.CrossRegionSurchargeCents >= 0 && in.CrossRegionSurchargeCents <= MaxSurchargeCents &&
		in.MaxCostDeviationPercent >= 0 && in.MaxCostDeviationPercent <= MaxDeviationPercent &&
		in.ConsolidationMaxAssignments >= 0 && in.ConsolidationMaxAssignments <= MaxConsolidationAssignments
}

var pbtNow = time.Date(2026, 10, 22, 14, 0, 0, 0, time.FixedZone("x", 3600))

// TestPublishProp: Publish accepts exactly the documents whose three levers are inside their documented
// ranges (a refusal is a validation error and creates nothing), gives the next version of a valid current
// one (and refuses a current version that has no next), raises one event stamped with that version, and
// what it creates round-trips through Snapshot and Restore.
func TestPublishProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in := Input{
			CrossRegionSurchargeCents:   rapid.IntRange(-5, MaxSurchargeCents+5).Draw(t, "surcharge"),
			MaxCostDeviationPercent:     rapid.IntRange(-5, MaxDeviationPercent+5).Draw(t, "deviation"),
			ConsolidationMaxAssignments: rapid.IntRange(-2, MaxConsolidationAssignments+3).Draw(t, "consolidation"),
		}
		current := rapid.SampledFrom([]int{-1, 0, 1, 41, MaxVersion - 1, MaxVersion}).Draw(t, "current")
		p, events, err := Publish(current, in, pbtNow)
		inRange := pbtInRange(in)
		switch {
		case current < 0 || current >= MaxVersion:
			if !errors.Is(err, ErrVersionNotNext) || p != nil || events != nil {
				t.Fatalf("current %d: %v", current, err)
			}
		case !inRange:
			if !errors.Is(err, shared.ErrValidation) || p != nil || events != nil {
				t.Fatalf("%+v: want a validation error, got %v", in, err)
			}
		default:
			if err != nil || p.Version() != current+1 || len(events) != 1 || events[0].AggregateVersion() != int64(current+1) {
				t.Fatalf("%+v current %d: %v %v", in, current, err, events)
			}
			pbtCheckPublished(t, p, in)
		}
	})
}

func pbtCheckPublished(t *rapid.T, p *Policy, in Input) {
	if p.CrossRegionSurchargeCents() != in.CrossRegionSurchargeCents || p.MaxCostDeviationPercent() != in.MaxCostDeviationPercent ||
		p.ConsolidationMaxAssignments() != in.ConsolidationMaxAssignments || !p.PublishedAt().Equal(pbtNow) || p.PublishedAt().Location() != time.UTC {
		t.Fatalf("the policy does not hold what was published: %+v", p.Snapshot())
	}
	back, err := Restore(p.Snapshot())
	if err != nil || !reflect.DeepEqual(back.Snapshot(), p.Snapshot()) {
		t.Fatalf("Restore(Snapshot()) = %v, %v", back, err)
	}
}

// TestRestoreRefusesWhatPublishCouldNotMakeProp: Restore accepts exactly the snapshots Publish could have
// produced (levers in range, version in 1..MaxVersion, publishedAt set); everything else is a corrupt row.
func TestRestoreRefusesWhatPublishCouldNotMakeProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := Snapshot{
			Version:                     rapid.SampledFrom([]int{-1, 0, 1, 7, MaxVersion, MaxVersion + 1}).Draw(t, "version"),
			CrossRegionSurchargeCents:   rapid.SampledFrom([]int{-1, 0, 500, MaxSurchargeCents, MaxSurchargeCents + 1}).Draw(t, "surcharge"),
			MaxCostDeviationPercent:     rapid.SampledFrom([]int{-1, 0, 20, MaxDeviationPercent, MaxDeviationPercent + 1}).Draw(t, "deviation"),
			ConsolidationMaxAssignments: rapid.SampledFrom([]int{-1, 0, 1, MaxConsolidationAssignments, MaxConsolidationAssignments + 1}).Draw(t, "consolidation"),
		}
		if rapid.Bool().Draw(t, "published") {
			s.PublishedAt = pbtNow
		}
		_, err := Restore(s)
		valid := s.Version >= 1 && s.Version <= MaxVersion && !s.PublishedAt.IsZero() &&
			s.CrossRegionSurchargeCents >= 0 && s.CrossRegionSurchargeCents <= MaxSurchargeCents &&
			s.MaxCostDeviationPercent >= 0 && s.MaxCostDeviationPercent <= MaxDeviationPercent &&
			s.ConsolidationMaxAssignments >= 0 && s.ConsolidationMaxAssignments <= MaxConsolidationAssignments
		if valid != (err == nil) || (!valid && !errors.Is(err, shared.ErrInvalidSnapshot)) {
			t.Fatalf("Restore(%+v) = %v, valid=%v", s, err, valid)
		}
	})
}
