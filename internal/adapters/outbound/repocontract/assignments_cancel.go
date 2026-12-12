package repocontract

import (
	"reflect"
	"testing"

	"github.com/claudioed/order-sourcing/internal/domain/assignment"
)

// requested builds a RELEASED assignment with a cancel request made at hour h
// (version 3), saved step by step.
func requested(t *testing.T, fx Fixture, id, order string, h int) *assignment.Assignment {
	t.Helper()
	a := released(t, id, order)
	saveHistory(t, fx, a)
	mustDo(t, func() error { _, err := a.RequestCancel("CUSTOMER_REQUEST", hours(h)); return err })
	save(t, fx, a)
	return a
}

// cancelRequestRoundTrip: a pending and an answered request read back as saved
// (ADR 0023).
func cancelRequestRoundTrip(t *testing.T, fx Fixture) {
	pending := requested(t, fx, "asg-pending", "ord-p", 3)
	answered := requested(t, fx, "asg-answered", "ord-a", 3)
	mustDo(t, func() error { _, err := answered.Lock(1, hours(4), hours(4)); return err })
	save(t, fx, answered)
	for _, want := range []*assignment.Assignment{pending, answered} {
		got, err := fx.Assignments.Get(ctx(), want.ID())
		if err != nil {
			t.Fatalf("Get %s: %v", want.ID(), err)
		}
		if got.CancelRequest() != want.CancelRequest() || !reflect.DeepEqual(got.Snapshot(), want.Snapshot()) {
			t.Fatalf("%s read back %+v, want %+v", want.ID(), got.CancelRequest(), want.CancelRequest())
		}
	}
}

// cancelRequestsDue: the RELEASED rows whose request is still pending and was
// made at or before the instant, by request instant then id, at most limit.
func cancelRequestsDue(t *testing.T, fx Fixture) {
	requested(t, fx, "asg-late", "ord-1", 5)
	requested(t, fx, "asg-0late", "ord-6", 5) // sorts first by id, after asg-b by instant
	requested(t, fx, asgB, "ord-2", 3)
	requested(t, fx, asgA, "ord-3", 3)
	answered := requested(t, fx, "asg-answered", "ord-4", 1)
	mustDo(t, func() error { _, err := answered.Lock(1, hours(2), hours(2)); return err })
	save(t, fx, answered)
	saveHistory(t, fx, released(t, "asg-plain", "ord-5"))
	due, err := fx.Assignments.CancelRequestsDue(ctx(), hours(3), 10)
	if err != nil || !reflect.DeepEqual(due, []assignment.ID{asgA, asgB}) {
		t.Fatalf("CancelRequestsDue = %v %v: only pending requests made at or before the instant, by instant then id", due, err)
	}
	due, _ = fx.Assignments.CancelRequestsDue(ctx(), hours(9), 10)
	if !reflect.DeepEqual(due, []assignment.ID{asgA, asgB, "asg-0late", "asg-late"}) {
		t.Fatalf("CancelRequestsDue = %v: by request instant first, then id", due)
	}
	due, _ = fx.Assignments.CancelRequestsDue(ctx(), hours(9), 1)
	if !reflect.DeepEqual(due, []assignment.ID{asgA}) {
		t.Fatalf("CancelRequestsDue limit = %v", due)
	}
	due, _ = fx.Assignments.CancelRequestsDue(ctx(), hours(2), 10)
	if len(due) != 0 {
		t.Fatalf("no pending request was made before hour 3: %v", due)
	}
}

// asgA and asgB are the ids that sort first among the due requests.
const (
	asgA = "asg-a"
	asgB = "asg-b"
)
