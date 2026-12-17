package report_test

import (
	"errors"
	"testing"

	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

func intp(v int) *int { return &v }

// The optional policy fields of a decision (ADR 0020): absent is valid, a
// version of 1 and an effective cost of 0 are the lowest valid values.
func TestValidateTheOptionalPolicyFieldsOfADecision(t *testing.T) {
	cases := []struct {
		name      string
		version   *int
		effective *int64
		valid     bool
	}{
		{"both absent", nil, nil, true},
		{"version 1 is the lowest", intp(1), nil, true},
		{"version 0 is refused", intp(0), nil, false},
		{"negative version is refused", intp(-1), nil, false},
		{"effective cost 0 is valid", nil, cents(0), true},
		{"effective cost -1 is refused", nil, cents(-1), false},
	}
	for _, c := range cases {
		e := decided()
		e.Decision.PolicyVersion, e.Decision.EffectiveCostCents = c.version, c.effective
		err := e.Validate()
		if c.valid && err != nil || !c.valid && !errors.Is(err, report.ErrInvalidEvent) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}
