package kafka_test

// The vendor's two cancel answers reach the use case with their meaning and
// their release: PurchaseOrderCancelled grants the pending request (the group
// is CANCELLED), PurchaseOrderCancelRefused denies it (the group LOCKs), and an
// answer naming another release than the pending one changes nothing.

import (
	"context"
	"testing"
	"time"

	consumer "github.com/claudioed/order-sourcing/internal/adapters/inbound/kafka"
	"github.com/claudioed/order-sourcing/internal/application/repository"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
)

// pendingCancel stores the placed group of the contract example as RELEASED on
// release 1 with a cancel request pending, and returns its id.
func pendingCancel(t *testing.T, f fixture) assignment.ID {
	t.Helper()
	ctx := context.Background()
	for _, ex := range consumedExamples(t) {
		if ex.Name == "CustomerOrderPlaced" {
			if err := f.consumerFor(ex.Topic).HandleMessage(ctx, bytesOf(t, ex.Event)); err != nil {
				t.Fatal(err)
			}
		}
	}
	list, err := f.store.Assignments().List(ctx, repository.AssignmentFilter{OrderID: "ord-51a0c9"})
	if err != nil || len(list) != 1 {
		t.Fatalf("placed: %v %v", list, err)
	}
	s := list[0].Snapshot()
	at := time.Date(2026, 10, 22, 14, 0, 0, 0, time.UTC)
	s.State = assignment.StateReleased
	s.Releases = []assignment.Release{{No: 1, NodeID: "node-v", ReleasedAt: at, RequiredShipBy: at.Add(4 * time.Hour), Outcome: assignment.OutcomePending}}
	s.ReleaseAt = time.Time{}
	s.Candidate = &assignment.Candidate{NodeID: "node-v", PickupDepartureID: "dep-1", PickupCutoffAt: at.Add(4 * time.Hour), ETA: at.Add(24 * time.Hour)}
	s.CancelRequest = assignment.CancelRequest{Reason: "CUSTOMER_REQUEST", RequestedAt: at}
	s.Version++
	a, err := assignment.Restore(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Assignments().Save(ctx, a); err != nil {
		t.Fatal(err)
	}
	return a.ID()
}

func TestVendorCancelAnswersAreRoutedWithTheirMeaningAndRelease(t *testing.T) {
	const p = "com.retailnetwork.partner.vendor-connectivity.purchaseorder."
	cases := []struct {
		typ       string
		releaseNo int
		want      assignment.State
	}{
		{p + "PurchaseOrderCancelled", 1, assignment.StateCancelled},
		{p + "PurchaseOrderCancelRefused", 1, assignment.StateLocked},
		{p + "PurchaseOrderCancelled", 2, assignment.StateReleased},
		{p + "PurchaseOrderCancelRefused", 2, assignment.StateReleased},
	}
	for _, c := range cases {
		f := newFixture()
		id := pendingCancel(t, f)
		data := map[string]any{"poNumber": "po-1", "assignmentId": string(id), "releaseNo": c.releaseNo,
			"reason": "CUSTOMER_REQUEST", "state": "ACCEPTED", "reasonCode": "CANCEL_AFTER_ACKNOWLEDGEMENT"}
		if err := f.consumerFor(consumer.VendorConnectivityTopic).HandleMessage(context.Background(), event(t, c.typ, "evt-answer", "po-1", data)); err != nil {
			t.Fatalf("%s r%d: %v", c.typ, c.releaseNo, err)
		}
		got, err := f.store.Assignments().Get(context.Background(), id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got.State() != c.want {
			t.Fatalf("%s releaseNo %d: state %v, want %s", c.typ, c.releaseNo, got.State(), c.want)
		}
	}
}
