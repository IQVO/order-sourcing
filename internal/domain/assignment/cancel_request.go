package assignment

import (
	"errors"
	"fmt"
	"time"

	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// CancelRequest is a cancel request passed on to the vendor of a RELEASED
// group (ADR 0023): the request's reason and instant, and whether it was
// answered. The zero value is "no request". A pending request keeps the group
// RELEASED until the vendor's acceptance (lock + refusal), rejection or expiry
// (cancel), or the answer timeout (cancel) decides it; Answered guards against
// a second answer.
type CancelRequest struct {
	Reason      string
	RequestedAt time.Time
	Answered    bool
}

// Pending reports a request that waits for its answer.
func (r CancelRequest) Pending() bool { return !r.RequestedAt.IsZero() && !r.Answered }

// CancelRequest returns the cancel request of the assignment (zero when none).
func (a *Assignment) CancelRequest() CancelRequest { return a.cancelRequest }

// RequestCancel records a cancel request on a RELEASED, unmerged assignment
// and raises FulfillmentCancelRequested: the group stays RELEASED and the
// purchase order of the pending release decides (ADR 0023). A repeat while
// the request is pending returns no events. Any other state is
// ErrIllegalTransition and a member of a live merge ErrCancelWhileMerged: the
// caller cancels or refuses those at once (Cancel, RefuseCancel).
func (a *Assignment) RequestCancel(reason string, now time.Time) ([]shared.Event, error) {
	if a.state != StateReleased {
		return nil, fmt.Errorf("%w: assignment %s is %s, a cancel is requested only while RELEASED", shared.ErrIllegalTransition, a.id, a.state)
	}
	if a.Merged() {
		return nil, fmt.Errorf("%w: assignment %s is a member of a merged release", ErrCancelWhileMerged, a.id)
	}
	if a.cancelRequest.Pending() {
		return nil, nil
	}
	if !shared.ValidTextN(reason, MaxReason) {
		return nil, shared.Invalid("reason must be 1 to %d printable characters", MaxReason)
	}
	a.cancelRequest = CancelRequest{Reason: reason, RequestedAt: shared.UTC(now)}
	a.touch(now)
	rel := a.releases[len(a.releases)-1]
	return []shared.Event{FulfillmentCancelRequested{Base: a.base(), ReleaseNo: rel.No, OrderID: a.orderID, GroupNo: a.groupNo, Reason: reason}}, nil
}

// AnswerStaleCancel cancels the assignment when its cancel request is still
// pending and was made at or before requestedBefore: the vendor never
// answered, so the request is granted (ADR 0023). Otherwise it returns no events.
func (a *Assignment) AnswerStaleCancel(requestedBefore, now time.Time) ([]shared.Event, error) {
	if !a.cancelRequest.Pending() || a.cancelRequest.RequestedAt.After(requestedBefore) {
		return nil, nil
	}
	return a.grantCancel(now), nil
}

// grantCancel answers the pending request by cancelling the assignment with
// the request's reason.
func (a *Assignment) grantCancel(now time.Time) []shared.Event {
	a.cancelRequest.Answered = true
	return a.cancel(a.cancelRequest.Reason, now)
}

// refuseRequestedCancel answers the pending request with a refusal next to
// the lock that the vendor's acceptance caused (already touched).
func (a *Assignment) refuseRequestedCancel() shared.Event {
	a.cancelRequest.Answered = true
	return FulfillmentCancelRefused{Base: a.base(), OrderID: a.orderID, GroupNo: a.groupNo, Reason: ReasonCancelAfterAcknowledgement}
}

// cancel moves the assignment to CANCELLED and raises FulfillmentCancelled. A
// request still pending is answered by it.
func (a *Assignment) cancel(reason string, now time.Time) []shared.Event {
	if a.cancelRequest.Pending() {
		a.cancelRequest.Answered = true
	}
	a.state = StateCancelled
	a.cancelReason = reason
	a.candidate = nil
	a.releaseAt = time.Time{}
	a.touch(now)
	return []shared.Event{FulfillmentCancelled{Base: a.base(), OrderID: a.orderID, GroupNo: a.groupNo, Reason: reason}}
}

// checkCancelRequest: a request has a reason and an instant; a pending one
// sits on a RELEASED, unmerged group; an answered one on a group the answer
// moved to LOCKED (or later) or CANCELLED.
func checkCancelRequest(s Snapshot) error {
	r := s.CancelRequest
	if r.RequestedAt.IsZero() {
		if r.Reason != "" || r.Answered {
			return errors.New("a cancel request without requestedAt has no reason and no answer")
		}
		return nil
	}
	if !shared.ValidTextN(r.Reason, MaxReason) {
		return errors.New("a cancel request has a reason")
	}
	if r.Answered {
		if !s.State.Committed() && s.State != StateCancelled {
			return errors.New("an answered cancel request leaves the group LOCKED or later, or CANCELLED")
		}
		return nil
	}
	if s.State != StateReleased || s.ConsolidatedInto != "" || len(s.Members) > 0 {
		return errors.New("a pending cancel request is on a RELEASED group that is not merged")
	}
	return nil
}
