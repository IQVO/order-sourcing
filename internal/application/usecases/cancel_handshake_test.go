package usecases_test

import (
	"context"
	"testing"
	"time"

	"github.com/claudioed/order-sourcing/internal/application/ports"
	"github.com/claudioed/order-sourcing/internal/application/usecases"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
	"github.com/claudioed/order-sourcing/internal/domain/network"
)

// handshakeEnv is a bench with the vendor cancel handshake on and one RELEASED group.
func handshakeEnv(t *testing.T) (*env, assignment.ID) {
	t.Helper()
	e := newEnv(t)
	e.deps.CancelHandshake = true
	id := e.queue()
	e.release(id)
	return e, id
}

func (e *env) cancel(evt string) {
	e.t.Helper()
	_, err := usecases.NewCancelAssignment(e.deps).Execute(context.Background(), cancelCmd(evt, "CUSTOMER_REQUEST", 1))
	e.must(err)
}

var releasedNames = []string{"FulfillmentQueued", "FulfillmentReleasedToNode", "FulfillmentSourcingDecided"}

func TestCancelHandshakeOffCancelsAReleasedGroupAtOnce(t *testing.T) {
	e, id := handshakeEnv(t)
	e.deps.CancelHandshake = false
	e.cancel("evt-1")
	if got := e.get(id); got.State() != assignment.StateCancelled || got.CancelRequest().Pending() {
		t.Fatalf("flag off: state %s, request %+v", got.State(), got.CancelRequest())
	}
	wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelled")...)
}

func TestCancelHandshakeRequestsTheVendorCancel(t *testing.T) {
	e, id := handshakeEnv(t)
	e.cancel("evt-1")
	e.cancel("evt-2")
	got := e.get(id)
	if got.State() != assignment.StateReleased || !got.CancelRequest().Pending() || got.CancelRequest().Reason != "CUSTOMER_REQUEST" {
		t.Fatalf("state %s, request %+v: the group stays RELEASED with a pending request", got.State(), got.CancelRequest())
	}
	wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelRequested")...)
}

func TestCancelHandshakeKeepsTheImmediateCancelOfAQueuedGroup(t *testing.T) {
	e := newEnv(t)
	e.deps.CancelHandshake = true
	id := e.queue()
	e.cancel("evt-1")
	if got := e.get(id); got.State() != assignment.StateCancelled {
		t.Fatalf("a QUEUED group cancels at once: %s", got.State())
	}
}

func TestCancelHandshakeKeepsTheImmediateCancelOnANonVendorNode(t *testing.T) {
	e, id := handshakeEnv(t)
	node, err := e.store.ReadModels().GetNode(context.Background(), e.get(id).CurrentNodeID())
	e.must(err)
	node.Operator = "NETWORK"
	e.must(e.store.ReadModels().PutNode(context.Background(), node))
	e.cancel("evt-1")
	if got := e.get(id); got.State() != assignment.StateCancelled {
		t.Fatalf("a group released to a node vendor-connectivity does not serve cancels at once: %s", got.State())
	}
}

// unknownNodes reads no node at all, as before network-topology registered it.
type unknownNodes struct{ ports.ReadModels }

func (unknownNodes) GetNode(context.Context, string) (network.Node, error) {
	return network.Node{}, ports.ErrNotFound
}

func TestCancelHandshakeKeepsTheImmediateCancelOnAnUnknownNode(t *testing.T) {
	e, id := handshakeEnv(t)
	e.deps.ReadModels = unknownNodes{e.deps.ReadModels}
	e.cancel("evt-1")
	if got := e.get(id); got.State() != assignment.StateCancelled || got.CancelRequest().Pending() {
		t.Fatalf("a node nobody registered cancels at once: %s %+v", got.State(), got.CancelRequest())
	}
	wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelled")...)
}

func TestCancelHandshakeAcceptanceLocksAndRefuses(t *testing.T) {
	e, id := handshakeEnv(t)
	e.cancel("evt-1")
	_, err := usecases.NewLockAssignment(e.deps).Execute(context.Background(), usecases.LockAssignmentCommand{AssignmentID: id, ReleaseNo: 1, AcceptedAt: h(1)})
	e.must(err)
	if got := e.get(id); got.State() != assignment.StateLocked || got.CancelRequest().Pending() {
		t.Fatalf("state %s, request %+v", got.State(), got.CancelRequest())
	}
	wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelRequested", "FulfillmentLocked", "FulfillmentCancelRefused")...)
}

func TestCancelHandshakeRefusalCancelsAndNeverResources(t *testing.T) {
	for _, outcome := range []assignment.Outcome{assignment.OutcomeRejected, assignment.OutcomeExpired} {
		t.Run(string(outcome), func(t *testing.T) {
			e, id := handshakeEnv(t)
			e.cancel("evt-1")
			_, err := usecases.NewHandleNodeRefusal(e.deps).Execute(context.Background(),
				usecases.HandleNodeRefusalCommand{AssignmentID: id, ReleaseNo: 1, Outcome: outcome, ReasonCode: "OUT_OF_STOCK"})
			e.must(err)
			got := e.get(id)
			if _, hasCandidate := got.Candidate(); got.State() != assignment.StateCancelled || hasCandidate || got.CancelReason() != "CUSTOMER_REQUEST" {
				t.Fatalf("state %s, candidate %v, reason %q", got.State(), hasCandidate, got.CancelReason())
			}
			wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelRequested", "FulfillmentCancelled")...)
		})
	}
}

func TestSweepAnswersAStaleCancelRequest(t *testing.T) {
	e, id := handshakeEnv(t)
	e.deps.CancelAnswerTTL = 10 * time.Minute
	e.cancel("evt-1")
	sweep := usecases.NewSweepQueue(e.deps, usecases.NewReleaseToNode(e.deps), usecases.NewReoptimiseAssignment(e.deps))
	e.clock.Advance(9 * time.Minute)
	res, err := sweep.Execute(context.Background(), "", 10)
	e.must(err)
	if res.CancelsAnswered != 0 || e.get(id).State() != assignment.StateReleased {
		t.Fatalf("a fresh request waits: %+v", res)
	}
	e.clock.Advance(time.Minute)
	res, err = sweep.Execute(context.Background(), "", 10)
	e.must(err)
	if res.CancelsAnswered != 1 || e.get(id).State() != assignment.StateCancelled {
		t.Fatalf("a request older than the TTL is granted: %+v, %s", res, e.get(id).State())
	}
	wantNames(t, e.eventNames(), append(releasedNames, "FulfillmentCancelRequested", "FulfillmentCancelled")...)
}

func TestSweepDefaultCancelAnswerTTL(t *testing.T) {
	e, id := handshakeEnv(t)
	e.cancel("evt-1")
	sweep := usecases.NewSweepQueue(e.deps, usecases.NewReleaseToNode(e.deps), usecases.NewReoptimiseAssignment(e.deps))
	e.clock.Advance(usecases.DefaultCancelAnswerTTL - time.Second)
	_, err := sweep.Execute(context.Background(), "", 10)
	e.must(err)
	if e.get(id).State() != assignment.StateReleased {
		t.Fatal("the default TTL is not over yet")
	}
	e.clock.Advance(time.Second)
	_, err = sweep.Execute(context.Background(), "", 10)
	e.must(err)
	if e.get(id).State() != assignment.StateCancelled {
		t.Fatal("the default TTL is over")
	}
}

// failingCancelRequests fails the listing of the stale cancel requests.
type failingCancelRequests struct{ ports.AssignmentRepository }

func (failingCancelRequests) CancelRequestsDue(context.Context, time.Time, int) ([]assignment.ID, error) {
	return nil, errBoom
}

func TestSweepKeepsReoptimisingWhenTheCancelRequestListingFails(t *testing.T) {
	e := newEnv(t)
	for _, o := range []string{"ord-1", "ord-2", "ord-3"} {
		queueOrder(e, o)
	}
	e.deps.Assignments = failingCancelRequests{e.assignments}
	res, err := newSweep(e).Execute(context.Background(), "", 2)
	wantErr(t, err, errBoom)
	if res.Reoptimised != 2 || res.Next != "asg-2" {
		t.Fatalf("the re-optimisation page runs after a failed cancel request listing: %+v", res)
	}
}
