package assignment

import (
	"time"

	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// GrantRequestedCancel applies the vendor's cancel of the purchase order of
// release no (PurchaseOrderCancelled, ADR 0023): while a cancel request is
// pending on that release, the group is cancelled with the request's reason,
// as an immediate cancel would. Without a pending request on release no (none
// was made, the acceptance or the answer timeout already answered it, or the
// answer names another release) it returns no events: the purchase order was
// cancelled for a reason this group already acted on.
func (a *Assignment) GrantRequestedCancel(no int, now time.Time) []shared.Event {
	if !a.answerable(no) {
		return nil
	}
	return a.grantCancel(now)
}

// DenyRequestedCancel applies the vendor's refusal of the cancel request of
// release no (PurchaseOrderCancelRefused, ADR 0023). The refusal is final and
// only follows the vendor's acceptance, so a pending request on that release
// locks the group and refuses the request (FulfillmentLocked and
// FulfillmentCancelRefused with CANCEL_AFTER_ACKNOWLEDGEMENT), exactly as the
// acceptance would. The usual order is acceptance first: the lock has then
// answered the request and the refusal returns no events, as it does for any
// group without a pending request on release no. The refusal carries no
// acceptance time, so when it is the one that locks (the acceptance was lost)
// lockedAt is now, the processing time of the refusal.
func (a *Assignment) DenyRequestedCancel(no int, now time.Time) []shared.Event {
	if !a.answerable(no) {
		return nil
	}
	rel, _ := a.pendingRelease(no)
	return append(a.lock(rel, nil, time.Time{}, now), a.refuseRequestedCancel())
}

// answerable reports a cancel request pending on the pending release no.
func (a *Assignment) answerable(no int) bool {
	if !a.cancelRequest.Pending() {
		return false
	}
	_, err := a.pendingRelease(no)
	return err == nil
}
