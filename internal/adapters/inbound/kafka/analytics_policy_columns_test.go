package kafka

import (
	"testing"

	"github.com/claudioed/order-sourcing/internal/adapters/kafka/cloudevents"
)

// The decision fact carries the policy version and the effective cost (ADR
// 0014 point 7); the projection keeps them for the regional report (ADR 0020).
func TestAnalyticsConsumerProjectsThePolicyVersionAndEffectiveCost(t *testing.T) {
	d := decisionData()
	d["policyVersion"], d["effectiveCostCents"] = 2, 1315
	p, dlq := handleOne(t, ownEvent(t, "FulfillmentSourcingDecided", cloudevents.StreamAnalytics, "asg-1", d))
	if len(dlq.msgs) != 0 || len(p.events) != 1 {
		t.Fatalf("projected %d, dlq %d", len(p.events), len(dlq.msgs))
	}
	dec := p.events[0].Decision
	if dec.PolicyVersion == nil || *dec.PolicyVersion != 2 || dec.EffectiveCostCents == nil || *dec.EffectiveCostCents != 1315 {
		t.Fatalf("decision = %+v", dec)
	}
}

func TestAnalyticsConsumerLeavesTheAbsentPolicyFieldsNil(t *testing.T) {
	p, _ := handleOne(t, ownEvent(t, "FulfillmentSourcingDecided", cloudevents.StreamAnalytics, "asg-1", decisionData()))
	if dec := p.events[0].Decision; dec.PolicyVersion != nil || dec.EffectiveCostCents != nil {
		t.Fatalf("absent fields must stay nil: %+v", dec)
	}
}

func TestAnalyticsConsumerDeadLettersAPolicyVersionBelowOne(t *testing.T) {
	d := decisionData()
	d["policyVersion"] = 0
	p, dlq := handleOne(t, ownEvent(t, "FulfillmentSourcingDecided", cloudevents.StreamAnalytics, "asg-1", d))
	if len(p.events) != 0 || len(dlq.msgs) != 1 {
		t.Fatalf("a policyVersion of 0 is poison: projected %d dlq %d", len(p.events), len(dlq.msgs))
	}
}
