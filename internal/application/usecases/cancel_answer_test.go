package usecases_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/claudioed/order-sourcing/internal/application/ports"
	"github.com/claudioed/order-sourcing/internal/application/usecases"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
)

const (
	poCancelledType     = "com.retailnetwork.partner.vendor-connectivity.purchaseorder.PurchaseOrderCancelled"
	poCancelRefusedType = "com.retailnetwork.partner.vendor-connectivity.purchaseorder.PurchaseOrderCancelRefused"
)

// answer applies one vendor cancel answer (granted = PurchaseOrderCancelled)
// to assignment id under the CloudEvents id evt.
func (e *env) answer(evt string, id assignment.ID, releaseNo int, granted bool) error {
	typ := poCancelRefusedType
	if granted {
		typ = poCancelledType
	}
	_, err := usecases.NewAnswerCancelRequest(e.deps).Execute(context.Background(), usecases.AnswerCancelRequestCommand{
		Meta: usecases.Meta{EventID: evt, EventType: typ}, AssignmentID: id, ReleaseNo: releaseNo, Granted: granted,
	})
	return err
}

func TestVendorCancelCompletesTheRequestedCancel(t *testing.T) {
	e, id := handshakeEnv(t)
	e.cancel("evt-1")
	e.must(e.answer("evt-2", id, 1, true))
	got := e.get(id)
	if got.State() != assignment.StateCancelled || got.CancelReason() != "CUSTOMER_REQUEST" || !got.CancelRequest().Answered {
		t.Fatalf("state %s reason %q request %+v", got.State(), got.CancelReason(), got.CancelRequest())
	}
	wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelRequested", "FulfillmentCancelled")...)
	e.must(e.answer("evt-2", id, 1, true))
	e.must(e.answer("evt-3", id, 1, true))
	wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelRequested", "FulfillmentCancelled")...)
}

func TestVendorCancelRefusalLocksAndRefusesOnce(t *testing.T) {
	e, id := handshakeEnv(t)
	e.cancel("evt-1")
	e.must(e.answer("evt-2", id, 1, false))
	got := e.get(id)
	if got.State() != assignment.StateLocked || !got.CancelRequest().Answered {
		t.Fatalf("state %s request %+v", got.State(), got.CancelRequest())
	}
	want := append(slices.Clone(releasedNames), "FulfillmentCancelRequested", "FulfillmentLocked", "FulfillmentCancelRefused")
	wantNames(t, e.eventNames(), want...)
	e.must(e.answer("evt-2", id, 1, false))
	e.must(e.answer("evt-3", id, 1, false))
	wantNames(t, e.eventNames(), want...)
}

func TestVendorCancelRefusalAfterTheAcceptanceAddsNothing(t *testing.T) {
	e, id := handshakeEnv(t)
	e.cancel("evt-1")
	_, err := usecases.NewLockAssignment(e.deps).Execute(context.Background(), usecases.LockAssignmentCommand{AssignmentID: id, ReleaseNo: 1, AcceptedAt: h(1)})
	e.must(err)
	e.must(e.answer("evt-2", id, 1, false))
	wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelRequested", "FulfillmentLocked", "FulfillmentCancelRefused")...)
}

func TestVendorCancelAnswerWithoutAPendingRequestIsANoOp(t *testing.T) {
	for _, granted := range []bool{true, false} {
		e, id := handshakeEnv(t)
		e.must(e.answer("evt-2", id, 1, granted))
		if got := e.get(id); got.State() != assignment.StateReleased {
			t.Fatalf("granted=%v: no request, state %s", granted, got.State())
		}
		e.cancel("evt-3")
		e.must(e.answer("evt-4", id, 2, granted))
		if got := e.get(id); got.State() != assignment.StateReleased || !got.CancelRequest().Pending() {
			t.Fatalf("granted=%v: a stale releaseNo leaves the request pending: %s %+v", granted, got.State(), got.CancelRequest())
		}
		wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelRequested")...)
	}
}

func TestVendorCancelAnswerForAnUnknownAssignment(t *testing.T) {
	e := newEnv(t)
	if err := e.answer("evt-1", "asg-unknown", 1, true); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound (acknowledged by the consumer)", err)
	}
}
