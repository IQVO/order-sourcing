package assignment

import (
	"testing"
)

func TestVendorCancelGrantsThePendingRequest(t *testing.T) {
	a := mustRequestCancel(t)
	events := a.GrantRequestedCancel(1, at(5))
	wantState(t, a, StateCancelled, 4)
	wantEvents(t, events, "FulfillmentCancelled")
	wantEventVersions(t, a, events)
	if e := events[0].(FulfillmentCancelled); e.Reason != "CUSTOMER_REQUEST" || e.OrderID != "ord-1" || e.GroupNo != 1 {
		t.Fatalf("cancelled = %+v", e)
	}
	if a.CancelReason() != "CUSTOMER_REQUEST" || !a.CancelRequest().Answered || a.Releases()[0].Outcome != OutcomePending {
		t.Fatalf("cancel facts: reason %q request %+v release %+v", a.CancelReason(), a.CancelRequest(), a.Releases()[0])
	}
	if _, err := Restore(a.Snapshot()); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	again := a.GrantRequestedCancel(1, at(6))
	wantEvents(t, again)
	wantState(t, a, StateCancelled, 4)
}

func TestVendorCancelWithoutAPendingRequestChangesNothing(t *testing.T) {
	cases := map[string]func() *Assignment{
		"no request":       func() *Assignment { return mustRelease(t) },
		"queued":           func() *Assignment { return mustQueue(t) },
		"locked":           func() *Assignment { return mustLock(t) },
		"answered by lock": func() *Assignment { a := mustRequestCancel(t); _, _ = a.Lock(1, at(4), at(4)); return a },
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			a := build()
			v, s := a.Version(), a.State()
			wantEvents(t, a.GrantRequestedCancel(1, at(9)))
			wantState(t, a, s, v)
		})
	}
}

func TestVendorCancelForAnotherReleaseChangesNothing(t *testing.T) {
	a := mustRequestCancel(t)
	wantEvents(t, a.GrantRequestedCancel(2, at(9)))
	wantEvents(t, a.GrantRequestedCancel(0, at(9)))
	wantState(t, a, StateReleased, 3)
	if !a.CancelRequest().Pending() {
		t.Fatal("a stale answer leaves the request pending")
	}
}

func TestVendorRefusalLocksAndRefusesThePendingRequest(t *testing.T) {
	a := mustRequestCancel(t)
	events := a.DenyRequestedCancel(1, at(5))
	wantState(t, a, StateLocked, 4)
	wantEvents(t, events, "FulfillmentLocked", "FulfillmentCancelRefused")
	wantEventVersions(t, a, events)
	if e := events[1].(FulfillmentCancelRefused); e.Reason != ReasonCancelAfterAcknowledgement || e.OrderID != "ord-1" || e.GroupNo != 1 {
		t.Fatalf("refused = %+v", e)
	}
	if !a.CancelRequest().Answered || a.Releases()[0].Outcome != OutcomeAccepted || !a.LockedAt().Equal(at(5)) {
		t.Fatalf("lock facts: request %+v release %+v lockedAt %v", a.CancelRequest(), a.Releases()[0], a.LockedAt())
	}
	if _, err := Restore(a.Snapshot()); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	wantEvents(t, a.DenyRequestedCancel(1, at(6)))
	wantState(t, a, StateLocked, 4)
}

func TestVendorRefusalAfterTheAcceptanceIsANoOp(t *testing.T) {
	a := mustRequestCancel(t)
	if _, err := a.Lock(1, at(4), at(4)); err != nil {
		t.Fatal(err)
	}
	wantEvents(t, a.DenyRequestedCancel(1, at(5)))
	wantState(t, a, StateLocked, 4)
}

func TestVendorRefusalWithoutAPendingRequestChangesNothing(t *testing.T) {
	cases := map[string]func() *Assignment{
		"no request":      func() *Assignment { return mustRelease(t) },
		"granted by TTL":  func() *Assignment { a := mustRequestCancel(t); _, _ = a.AnswerStaleCancel(at(9), at(9)); return a },
		"another release": func() *Assignment { return mustRequestCancel(t) },
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			a := build()
			v, s := a.Version(), a.State()
			no := 1
			if name == "another release" {
				no = 2
			}
			wantEvents(t, a.DenyRequestedCancel(no, at(9)))
			wantState(t, a, s, v)
		})
	}
}
