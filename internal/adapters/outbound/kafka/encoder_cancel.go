package kafka

import (
	"fmt"

	"github.com/claudioed/order-sourcing/internal/domain/assignment"
	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// cancelRequestedData is the FulfillmentCancelRequested payload (ADR 0023):
// the release whose purchase order decides the request.
type cancelRequestedData struct {
	AssignmentID string `json:"assignmentId"`
	ReleaseNo    int    `json:"releaseNo"`
	OrderID      string `json:"orderId"`
	GroupNo      int    `json:"groupNo"`
	Reason       string `json:"reason"`
}

// cancelPayload maps the three cancel events to their wire data: the answer
// to a cancel request (FulfillmentCancelled, FulfillmentCancelRefused) and the
// request passed on to the vendor (FulfillmentCancelRequested, ADR 0023).
func cancelPayload(ev shared.Event) (any, error) {
	id := ev.SubjectID()
	switch e := ev.(type) {
	case assignment.FulfillmentCancelled:
		return cancelledData{id, e.OrderID, e.GroupNo, e.Reason}, nil
	case assignment.FulfillmentCancelRefused:
		return cancelledData{id, e.OrderID, e.GroupNo, e.Reason}, nil
	case assignment.FulfillmentCancelRequested:
		return cancelRequestedData{id, e.ReleaseNo, e.OrderID, e.GroupNo, e.Reason}, nil
	default:
		return nil, fmt.Errorf("kafka encoder: no cancel wire form for %T", ev)
	}
}
