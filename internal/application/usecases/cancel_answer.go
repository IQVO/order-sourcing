package usecases

import (
	"context"
	"log/slog"
	"time"

	"github.com/claudioed/order-sourcing/internal/application/views"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// AnswerCancelRequestCommand is the input of AnswerCancelRequest: the vendor's
// answer to a cancel request on release ReleaseNo. Granted is true for
// PurchaseOrderCancelled and false for PurchaseOrderCancelRefused.
type AnswerCancelRequestCommand struct {
	Meta
	AssignmentID assignment.ID
	ReleaseNo    int
	Granted      bool
}

// AnswerCancelRequest reacts to vendor-connectivity's answer to
// FulfillmentCancelRequested (ADR 0023).
type AnswerCancelRequest struct{ writer }

// NewAnswerCancelRequest builds the use case.
func NewAnswerCancelRequest(d Deps) *AnswerCancelRequest { return &AnswerCancelRequest{writer{d}} }

// Execute completes (Granted) or refuses the cancel request pending on the
// release. A granted request cancels the group as an immediate cancel would
// (FulfillmentCancelled); a refused one locks it and raises
// FulfillmentCancelRefused (CANCEL_AFTER_ACKNOWLEDGEMENT), unless the
// acceptance already did. An answer for a group with no request pending on
// that release changes nothing and is logged. A redelivery is skipped by the
// inbox; an unknown assignment is ports.ErrNotFound, which the consumer
// acknowledges.
func (uc *AnswerCancelRequest) Execute(ctx context.Context, cmd AnswerCancelRequestCommand) (views.Assignment, error) {
	noop := false
	v, err := uc.mutate(ctx, cmd.Meta, cmd.AssignmentID,
		func(_ context.Context, a *assignment.Assignment, now time.Time) ([]shared.Event, error) {
			var events []shared.Event
			if cmd.Granted {
				events = a.GrantRequestedCancel(cmd.ReleaseNo, now)
			} else {
				events = a.DenyRequestedCancel(cmd.ReleaseNo, now)
			}
			noop = len(events) == 0
			return events, nil
		})
	if err == nil && noop {
		slog.InfoContext(ctx, "vendor cancel answer for no pending cancel request",
			"assignmentId", sanitizeLog(string(cmd.AssignmentID)), "releaseNo", cmd.ReleaseNo, "granted", cmd.Granted)
	}
	return v, err
}
