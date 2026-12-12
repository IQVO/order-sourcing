package assignment

import (
	"testing"
	"time"

	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

func mustRequestCancel(t *testing.T) *Assignment {
	t.Helper()
	a := mustRelease(t)
	if _, err := a.RequestCancel("CUSTOMER_REQUEST", at(3)); err != nil {
		t.Fatalf("RequestCancel: %v", err)
	}
	return a
}

func TestRequestCancelKeepsTheGroupReleased(t *testing.T) {
	a := mustRelease(t)
	events, err := a.RequestCancel("CUSTOMER_REQUEST", at(3))
	wantNoErr(t, err)
	wantState(t, a, StateReleased, 3)
	wantEvents(t, events, "FulfillmentCancelRequested")
	wantEventVersions(t, a, events)
	e := events[0].(FulfillmentCancelRequested)
	if e.ReleaseNo != 1 || e.OrderID != "ord-1" || e.GroupNo != 1 || e.Reason != "CUSTOMER_REQUEST" {
		t.Fatalf("requested = %+v", e)
	}
	r := a.CancelRequest()
	if r != (CancelRequest{Reason: "CUSTOMER_REQUEST", RequestedAt: at(3)}) || !r.Pending() {
		t.Fatalf("cancel request = %+v", r)
	}
	if a.Releases()[0].Outcome != OutcomePending || a.CancelReason() != "" {
		t.Fatal("a request changes neither the release nor the cancel reason")
	}
}

func TestRequestCancelRepeatIsANoOp(t *testing.T) {
	a := mustRequestCancel(t)
	events, err := a.RequestCancel("OTHER", at(4))
	wantNoErr(t, err)
	wantEvents(t, events)
	wantState(t, a, StateReleased, 3)
	if a.CancelRequest().Reason != "CUSTOMER_REQUEST" || !a.CancelRequest().RequestedAt.Equal(at(3)) {
		t.Fatalf("a repeat must keep the first request, got %+v", a.CancelRequest())
	}
}

func TestRequestCancelRefusals(t *testing.T) {
	_, err := mustQueue(t).RequestCancel("X", at(3))
	wantErr(t, err, shared.ErrIllegalTransition)
	_, err = mustLock(t).RequestCancel("X", at(3))
	wantErr(t, err, shared.ErrIllegalTransition)
	_, err = mustRelease(t).RequestCancel("", at(3))
	wantErr(t, err, shared.ErrValidation)
	_, err = mustRelease(t).RequestCancel("bad\x00", at(3))
	wantErr(t, err, shared.ErrValidation)
	merged := mustRelease(t)
	merged.members = []ID{"asg-2"}
	v := merged.Version()
	_, err = merged.RequestCancel("X", at(3))
	wantErr(t, err, ErrCancelWhileMerged)
	if merged.Version() != v || merged.CancelRequest() != (CancelRequest{}) {
		t.Fatal("a refused request changes nothing")
	}
}

func TestAcceptanceWhileACancelIsRequestedLocksAndRefuses(t *testing.T) {
	a := mustRequestCancel(t)
	events, err := a.Lock(1, at(4), at(5))
	wantNoErr(t, err)
	wantState(t, a, StateLocked, 4)
	wantEvents(t, events, "FulfillmentLocked", "FulfillmentCancelRefused")
	wantEventVersions(t, a, events)
	refused := events[1].(FulfillmentCancelRefused)
	if refused.Reason != ReasonCancelAfterAcknowledgement || refused.OrderID != "ord-1" || refused.GroupNo != 1 {
		t.Fatalf("refused = %+v", refused)
	}
	if r := a.CancelRequest(); !r.Answered || r.Pending() {
		t.Fatalf("the request must be answered, got %+v", r)
	}
	again, err := a.Lock(1, at(4), at(6))
	wantNoErr(t, err)
	wantEvents(t, again)
}

func TestAcceptanceWithoutACancelRequestOnlyLocks(t *testing.T) {
	a := mustRelease(t)
	events, err := a.Lock(1, at(4), at(5))
	wantNoErr(t, err)
	wantEvents(t, events, "FulfillmentLocked")
	if a.CancelRequest() != (CancelRequest{}) {
		t.Fatal("a lock without a request records none")
	}
}

func TestRefusalWhileACancelIsRequestedCancels(t *testing.T) {
	for _, outcome := range []Outcome{OutcomeRejected, OutcomeExpired} {
		t.Run(string(outcome), func(t *testing.T) {
			a := mustRequestCancel(t)
			events, err := a.RefuseRelease(1, outcome, "NO_STOCK", cand("node-b"), at(6), at(5))
			wantNoErr(t, err)
			wantState(t, a, StateCancelled, 4)
			wantEvents(t, events, "FulfillmentCancelled")
			wantEventVersions(t, a, events)
			if e := events[0].(FulfillmentCancelled); e.Reason != "CUSTOMER_REQUEST" || e.OrderID != "ord-1" || e.GroupNo != 1 {
				t.Fatalf("cancelled = %+v", e)
			}
			rel := a.Releases()[0]
			if rel.Outcome != outcome || rel.ReasonCode != "NO_STOCK" {
				t.Fatalf("release = %+v", rel)
			}
			if a.CancelReason() != "CUSTOMER_REQUEST" || len(a.ExcludedNodes()) != 0 || !a.ReleaseAt().IsZero() || a.CurrentNodeID() != "node-a" {
				t.Fatalf("cancel facts: reason %q excluded %v releaseAt %v node %q", a.CancelReason(), a.ExcludedNodes(), a.ReleaseAt(), a.CurrentNodeID())
			}
			if _, ok := a.Candidate(); ok {
				t.Fatal("a cancelled group has no candidate")
			}
			if r := a.CancelRequest(); !r.Answered {
				t.Fatalf("the request must be answered, got %+v", r)
			}
		})
	}
}

func TestRefusalWhileACancelIsRequestedStillValidates(t *testing.T) {
	a := mustRequestCancel(t)
	_, err := a.RefuseRelease(2, OutcomeRejected, "", nil, time.Time{}, at(5))
	wantErr(t, err, ErrReleaseNotPending)
	_, err = a.RefuseRelease(1, OutcomeAccepted, "", nil, time.Time{}, at(5))
	wantErr(t, err, shared.ErrValidation)
	wantState(t, a, StateReleased, 3)
}

func TestAnswerStaleCancel(t *testing.T) {
	a := mustRequestCancel(t)
	events, err := a.AnswerStaleCancel(at(3).Add(-time.Second), at(4))
	wantNoErr(t, err)
	wantEvents(t, events)
	wantState(t, a, StateReleased, 3)
	events, err = a.AnswerStaleCancel(at(3), at(4))
	wantNoErr(t, err)
	wantState(t, a, StateCancelled, 4)
	wantEvents(t, events, "FulfillmentCancelled")
	wantEventVersions(t, a, events)
	if e := events[0].(FulfillmentCancelled); e.Reason != "CUSTOMER_REQUEST" {
		t.Fatalf("cancelled = %+v", e)
	}
	if a.Releases()[0].Outcome != OutcomePending || !a.CancelRequest().Answered {
		t.Fatalf("the pending release stays, the request is answered: %+v %+v", a.Releases()[0], a.CancelRequest())
	}
	again, err := a.AnswerStaleCancel(at(9), at(9))
	wantNoErr(t, err)
	wantEvents(t, again)
	wantState(t, a, StateCancelled, 4)
}

func TestAnswerStaleCancelWithoutARequestChangesNothing(t *testing.T) {
	a := mustRelease(t)
	events, err := a.AnswerStaleCancel(at(9), at(9))
	wantNoErr(t, err)
	wantEvents(t, events)
	wantState(t, a, StateReleased, 2)
}

func TestImmediateCancelAnswersAPendingRequest(t *testing.T) {
	a := mustRequestCancel(t)
	events, err := a.Cancel("CUSTOMER_REQUEST", at(4))
	wantNoErr(t, err)
	wantEvents(t, events, "FulfillmentCancelled")
	if !a.CancelRequest().Answered {
		t.Fatal("an immediate cancel answers the pending request")
	}
	if _, err := Restore(a.Snapshot()); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	q := mustQueue(t)
	_, err = q.Cancel("X", at(1))
	wantNoErr(t, err)
	if q.CancelRequest() != (CancelRequest{}) {
		t.Fatal("a cancel without a request records none")
	}
}

func TestSnapshotKeepsTheCancelRequest(t *testing.T) {
	for name, a := range map[string]*Assignment{"pending": mustRequestCancel(t), "answered": func() *Assignment {
		a := mustRequestCancel(t)
		_, _ = a.Lock(1, at(4), at(4))
		return a
	}()} {
		t.Run(name, func(t *testing.T) {
			b, err := Restore(a.Snapshot())
			wantNoErr(t, err)
			if b.CancelRequest() != a.CancelRequest() || b.CancelRequest().RequestedAt.IsZero() {
				t.Fatalf("round trip = %+v, want %+v", b.CancelRequest(), a.CancelRequest())
			}
		})
	}
}

func TestRestoreRejectsAnInconsistentCancelRequest(t *testing.T) {
	pending := func() Snapshot { return mustRequestCancel(t).Snapshot() }
	cases := map[string]func() Snapshot{
		"reason without instant": func() Snapshot { s := mustRelease(t).Snapshot(); s.CancelRequest.Reason = "X"; return s },
		"answer without instant": func() Snapshot { s := mustLock(t).Snapshot(); s.CancelRequest.Answered = true; return s },
		"instant without reason": func() Snapshot { s := pending(); s.CancelRequest.Reason = ""; return s },
		"pending on QUEUED": func() Snapshot {
			s := mustQueue(t).Snapshot()
			s.CancelRequest = CancelRequest{Reason: "X", RequestedAt: at(1)}
			return s
		},
		"pending on LOCKED": func() Snapshot {
			s := mustLock(t).Snapshot()
			s.CancelRequest = CancelRequest{Reason: "X", RequestedAt: at(1)}
			return s
		},
		"pending on a follower": func() Snapshot { s := pending(); s.ConsolidatedInto = "asg-0"; return s },
		"pending on a carrier":  func() Snapshot { s := pending(); s.Members = []ID{"asg-2"}; return s },
		"answered on RELEASED":  func() Snapshot { s := pending(); s.CancelRequest.Answered = true; return s },
		"answered on QUEUED": func() Snapshot {
			s := mustQueue(t).Snapshot()
			s.CancelRequest = CancelRequest{Reason: "X", RequestedAt: at(1), Answered: true}
			return s
		},
	}
	for name, snap := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Restore(snap()); err == nil {
				t.Fatal("Restore accepted an inconsistent cancel request")
			}
		})
	}
	answered := mustRequestCancel(t)
	_, _ = answered.AnswerStaleCancel(at(9), at(9))
	if _, err := Restore(answered.Snapshot()); err != nil {
		t.Fatalf("an answered request on a CANCELLED group is valid: %v", err)
	}
}
