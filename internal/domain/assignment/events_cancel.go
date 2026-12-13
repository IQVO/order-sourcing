package assignment

import "github.com/claudioed/order-sourcing/internal/domain/shared"

// FulfillmentCancelRequested is raised by RequestCancel: a cancel request for
// a group released to a vendor node is passed on to the vendor before the
// group is cancelled (ADR 0023). The group stays RELEASED until the vendor's
// answer or the answer timeout decides it.
type FulfillmentCancelRequested struct {
	Base
	ReleaseNo int
	OrderID   string
	GroupNo   int
	Reason    string
}

// EventName returns "FulfillmentCancelRequested".
func (FulfillmentCancelRequested) EventName() string { return "FulfillmentCancelRequested" }

var _ shared.Event = FulfillmentCancelRequested{}
