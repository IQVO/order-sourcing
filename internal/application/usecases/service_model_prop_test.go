package usecases_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/order-sourcing/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/order-sourcing/internal/adapters/outbound/kafka"
	"github.com/claudioed/order-sourcing/internal/adapters/outbound/memory"
	"github.com/claudioed/order-sourcing/internal/application/ports"
	"github.com/claudioed/order-sourcing/internal/application/repository"
	"github.com/claudioed/order-sourcing/internal/application/usecases"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// The model-based test of the assignment service: QueueAssignment, ReleaseToNode, HandleNodeRefusal,
// LockAssignment, MarkShipped, MarkDelivered, CancelAssignment and the read side (Queries) driven in
// random order over the in-memory store, and checked against an independent model of every
// assignment (state, version, node, excluded nodes, releases, tracking numbers) and of the published
// events. Every Kafka-triggered command carries a CloudEvents id (Meta): a replay of a processed id
// answers nothing, changes nothing and publishes nothing (the inbox). Every event the outbox holds is
// encoded by the real encoder and decoded as CloudEvents 1.0: type, subject, source and topic match the
// model. The network is the one of the other use-case tests: fc-a (in region) is preferred over fc-b.

// svcAsg is the model of one stored assignment.
type svcAsg struct {
	id        assignment.ID
	order     string
	state     assignment.State
	version   int64
	node      string
	excluded  map[string]bool
	releases  int
	accepted  bool // the last release was accepted
	tracking  []string
	delivered map[string]bool
}

// svcEv is one event the model expects: its name and subject (the assignment id).
type svcEv struct{ name, subject string }

// svcAnalytics are the events published on the analytics topic only (AGENTS.md, ADR 0013).
var svcAnalytics = map[string]bool{"FulfillmentQueued": true, "FulfillmentDelivered": true, "FulfillmentSourcingDecided": true}

var svcNodes = []string{"fc-a", "fc-b"}

const svcUnknown assignment.ID = "asg-missing"

type svcHarness struct {
	t     *rapid.T
	store *memory.Store
	deps  usecases.Deps
	cov   *svcCoverage
	enc   kafka.Encoder

	asgs      []*svcAsg
	byOrder   map[string]*svcAsg
	seenIDs   map[assignment.ID]bool
	orders    int
	events    int
	want      []svcEv
	published int
	done      []func() error // replays of processed Kafka messages
}

type svcCoverage struct {
	actions map[string]int
	states  map[assignment.State]int
}

func newSvcHarness(tt *testing.T, t *rapid.T, cov *svcCoverage) *svcHarness {
	e := &env{t: tt, store: memory.NewStore()}
	e.seed()
	s := e.store
	ids := 0
	return &svcHarness{
		t: t, store: s, cov: cov, byOrder: map[string]*svcAsg{}, seenIDs: map[assignment.ID]bool{},
		deps: usecases.Deps{
			Assignments: s.Assignments(), ReadModels: s.ReadModels(), World: s.World(), Outbox: s.Outbox(), Inbox: s.Inbox(),
			UoW: s.UnitOfWork(), Clock: memory.NewClock(t0), IDs: &memory.SequentialIDs{},
		},
		enc: kafka.Encoder{NewID: func() string { ids++; return fmt.Sprintf("ce-%d", ids) }},
	}
}

func (h *svcHarness) meta(kind string) usecases.Meta {
	h.events++
	return usecases.Meta{EventID: fmt.Sprintf("evt-%d", h.events), EventType: "com.retailnetwork.test." + kind}
}

func (h *svcHarness) expect(a *svcAsg, names ...string) {
	for _, n := range names {
		h.want = append(h.want, svcEv{name: n, subject: string(a.id)})
	}
}

// pick draws a modelled assignment, or nil (the unknown id) one time in eight.
func (h *svcHarness) pick(label string) *svcAsg {
	if len(h.asgs) == 0 || rapid.IntRange(0, 7).Draw(h.t, label+"Unknown") == 0 {
		return nil
	}
	return rapid.SampledFrom(h.asgs).Draw(h.t, label)
}

func idOf(a *svcAsg) assignment.ID {
	if a == nil {
		return svcUnknown
	}
	return a.id
}

func (h *svcHarness) wantErr(action string, got, want error) {
	switch {
	case want != nil && !errors.Is(got, want):
		h.t.Fatalf("%s: err = %v, want %v", action, got, want)
	case want == nil && got != nil:
		h.t.Fatalf("%s: unexpected %v", action, got)
	}
}

// remember keeps a processed Kafka command for the replay action.
func (h *svcHarness) remember(err error, replay func() error) {
	if err == nil {
		h.done = append(h.done, replay)
	}
}

// nextNode is the node the search picks: fc-a (in region) unless excluded, then fc-b, else none.
func (a *svcAsg) nextNode() string {
	for _, n := range svcNodes {
		if !a.excluded[n] {
			return n
		}
	}
	return ""
}

func (a *svcAsg) committed() bool {
	return a.state == assignment.StateLocked || a.state == assignment.StateShipped || a.state == assignment.StateDelivered
}

func (h *svcHarness) place() {
	h.orders++
	order := fmt.Sprintf("ord-%d", h.orders)
	cmd := placed("", group(1, "prm-"+order, assignment.TierNextDay))
	cmd.OrderID, cmd.Meta = order, h.meta("CustomerOrderPlaced")
	got, err := usecases.NewQueueAssignment(h.deps).Execute(context.Background(), cmd)
	h.wantErr("place", err, nil)
	if len(got) != 1 || got[0].State != string(assignment.StateQueued) || got[0].Candidate == nil || got[0].Candidate.NodeID != "fc-a" {
		h.t.Fatalf("place: %+v", got)
	}
	id := assignment.ID(got[0].AssignmentID)
	if h.seenIDs[id] || id == svcUnknown {
		h.t.Fatalf("place: id %s is not fresh", id)
	}
	h.seenIDs[id] = true
	a := &svcAsg{id: id, order: order, state: assignment.StateQueued, version: 1, node: "fc-a", excluded: map[string]bool{}, delivered: map[string]bool{}}
	h.asgs, h.byOrder[order] = append(h.asgs, a), a
	h.expect(a, "FulfillmentQueued")
	h.remember(err, func() error {
		out, err := usecases.NewQueueAssignment(h.deps).Execute(context.Background(), cmd)
		if err == nil && out != nil {
			return fmt.Errorf("replayed order answered %+v", out)
		}
		return err
	})
}

// placeAgain re-sends a queued order under a new CloudEvents id: the group exists, nothing is created.
func (h *svcHarness) placeAgain() {
	if len(h.asgs) == 0 {
		h.t.Skip("no order yet")
	}
	a := rapid.SampledFrom(h.asgs).Draw(h.t, "order")
	cmd := placed("", group(1, "prm-"+a.order, assignment.TierNextDay))
	cmd.OrderID, cmd.Meta = a.order, h.meta("CustomerOrderPlaced")
	got, err := usecases.NewQueueAssignment(h.deps).Execute(context.Background(), cmd)
	h.wantErr("placeAgain", err, nil)
	if len(got) != 0 {
		h.t.Fatalf("placeAgain: a repeated order queued %+v", got)
	}
}

func (h *svcHarness) release() { h.releaseOf(h.pick("release")) }

func (h *svcHarness) releaseOf(a *svcAsg) {
	_, err := usecases.NewReleaseToNode(h.deps).Execute(context.Background(), idOf(a))
	switch {
	case a == nil:
		h.wantErr("release", err, ports.ErrNotFound)
	case a.state != assignment.StateQueued: // a second timer firing leaves it alone
		h.wantErr("release", err, nil)
	case a.nextNode() == "":
		h.wantErr("release", err, nil)
		a.state, a.version = assignment.StateUnsourceable, a.version+1
		h.expect(a, "FulfillmentUnsourceable")
	default:
		h.wantErr("release", err, nil)
		next := a.nextNode()
		if next != a.node {
			h.expect(a, "FulfillmentReassigned")
		}
		h.expect(a, "FulfillmentReleasedToNode", "FulfillmentSourcingDecided")
		a.state, a.version, a.node, a.releases, a.accepted = assignment.StateReleased, a.version+1, next, a.releases+1, false
	}
}

// releaseNo draws the release number of a vendor outcome: the last one, or one that never existed.
func (h *svcHarness) releaseNo(a *svcAsg) int {
	if a == nil {
		return 1
	}
	return a.releases + rapid.IntRange(0, 3).Draw(h.t, "staleNo")/3
}

func (h *svcHarness) refuse() {
	a := h.pick("refuse")
	h.refuseOf(a, h.releaseNo(a))
}

func (h *svcHarness) refuseOf(a *svcAsg, no int) {
	outcome := rapid.SampledFrom([]assignment.Outcome{assignment.OutcomeRejected, assignment.OutcomeExpired}).Draw(h.t, "outcome")
	cmd := usecases.HandleNodeRefusalCommand{Meta: h.meta("PurchaseOrderRejected"), AssignmentID: idOf(a), ReleaseNo: no, Outcome: outcome}
	_, err := usecases.NewHandleNodeRefusal(h.deps).Execute(context.Background(), cmd)
	switch {
	case a == nil:
		h.wantErr("refuse", err, ports.ErrNotFound)
	case a.committed():
		h.wantErr("refuse", err, assignment.ErrAssignmentLocked)
	case a.state != assignment.StateReleased || no != a.releases:
		h.wantErr("refuse", err, assignment.ErrReleaseNotPending)
	default:
		h.wantErr("refuse", err, nil)
		a.excluded[a.node] = true
		a.version++
		if next := a.nextNode(); next != "" {
			h.expect(a, "FulfillmentReassigned")
			a.state, a.node = assignment.StateQueued, next
		} else {
			h.expect(a, "FulfillmentUnsourceable")
			a.state = assignment.StateUnsourceable
		}
	}
	h.remember(err, func() error {
		_, err := usecases.NewHandleNodeRefusal(h.deps).Execute(context.Background(), cmd)
		return err
	})
}

func (h *svcHarness) lock() {
	a := h.pick("lock")
	h.lockOf(a, h.releaseNo(a))
}

func (h *svcHarness) lockOf(a *svcAsg, no int) {
	cmd := usecases.LockAssignmentCommand{Meta: h.meta("PurchaseOrderAccepted"), AssignmentID: idOf(a), ReleaseNo: no, AcceptedAt: svcAt(1)}
	_, err := usecases.NewLockAssignment(h.deps).Execute(context.Background(), cmd)
	switch {
	case a == nil:
		h.wantErr("lock", err, ports.ErrNotFound)
	case a.committed() && a.accepted && no == a.releases:
		h.wantErr("lock", err, nil) // a repeat of the acceptance
	case a.committed():
		h.wantErr("lock", err, assignment.ErrAssignmentLocked)
	case a.state == assignment.StateCancelled:
		h.wantErr("lock", err, shared.ErrIllegalTransition)
	case a.state != assignment.StateReleased || no != a.releases:
		h.wantErr("lock", err, assignment.ErrReleaseNotPending)
	default:
		h.wantErr("lock", err, nil)
		h.expect(a, "FulfillmentLocked")
		a.state, a.version, a.accepted = assignment.StateLocked, a.version+1, true
	}
	h.remember(err, func() error {
		_, err := usecases.NewLockAssignment(h.deps).Execute(context.Background(), cmd)
		return err
	})
}

func (h *svcHarness) ship() { h.shipOf(h.pick("ship")) }

func (h *svcHarness) shipOf(a *svcAsg) {
	n := rapid.IntRange(1, 2).Draw(h.t, "packages")
	tracking := make([]string, n)
	for i := range tracking {
		tracking[i] = fmt.Sprintf("trk-%s-%d", idOf(a), i+1)
	}
	cmd := usecases.MarkShippedCommand{Meta: h.meta("VendorShipmentConfirmed"), AssignmentID: idOf(a), TrackingNumbers: tracking, ShippedAt: svcAt(2)}
	_, err := usecases.NewMarkShipped(h.deps).Execute(context.Background(), cmd)
	switch {
	case a == nil:
		h.wantErr("ship", err, ports.ErrNotFound)
	case a.state == assignment.StateShipped || a.state == assignment.StateDelivered:
		h.wantErr("ship", err, nil)
	case a.state != assignment.StateLocked:
		h.wantErr("ship", err, shared.ErrIllegalTransition)
	default:
		h.wantErr("ship", err, nil)
		h.expect(a, "FulfillmentShipped")
		a.state, a.version, a.tracking = assignment.StateShipped, a.version+1, tracking
	}
	h.remember(err, func() error { _, err := usecases.NewMarkShipped(h.deps).Execute(context.Background(), cmd); return err })
}

func (h *svcHarness) deliver() {
	a := h.pick("deliver")
	tn := "trk-unknown"
	if a != nil && len(a.tracking) > 0 && rapid.IntRange(0, 4).Draw(h.t, "unknownTn") > 0 {
		tn = rapid.SampledFrom(a.tracking).Draw(h.t, "tn")
	}
	h.deliverOf(a, tn)
}

func (h *svcHarness) deliverOf(a *svcAsg, tn string) {
	cmd := usecases.MarkDeliveredCommand{Meta: h.meta("PackageDelivered"), AssignmentID: idOf(a), TrackingNumber: tn, DeliveredAt: svcAt(3)}
	_, err := usecases.NewMarkDelivered(h.deps).Execute(context.Background(), cmd)
	switch {
	case a == nil:
		h.wantErr("deliver", err, ports.ErrNotFound)
	case a.state == assignment.StateDelivered:
		h.wantErr("deliver", err, nil)
	case a.state != assignment.StateShipped:
		h.wantErr("deliver", err, shared.ErrIllegalTransition)
	case !slices.Contains(a.tracking, tn):
		h.wantErr("deliver", err, shared.ErrValidation)
	case a.delivered[tn]:
		h.wantErr("deliver", err, nil)
	default:
		h.wantErr("deliver", err, nil)
		a.delivered[tn], a.version = true, a.version+1
		if len(a.delivered) == len(a.tracking) {
			h.expect(a, "FulfillmentDelivered")
			a.state = assignment.StateDelivered
		}
	}
	h.remember(err, func() error {
		_, err := usecases.NewMarkDelivered(h.deps).Execute(context.Background(), cmd)
		return err
	})
}

func (h *svcHarness) cancel() {
	a := h.pick("cancel")
	order := "ord-missing"
	if a != nil {
		order = a.order
	}
	cmd := usecases.CancelAssignmentCommand{Meta: h.meta("CustomerOrderCancelled"), OrderID: order, GroupNos: []int{1}}
	got, err := usecases.NewCancelAssignment(h.deps).Execute(context.Background(), cmd)
	h.wantErr("cancel", err, nil)
	switch {
	case a == nil: // a group this service never queued is skipped
		if len(got) != 0 {
			h.t.Fatalf("cancel of an unknown order answered %+v", got)
		}
	case a.state == assignment.StateCancelled:
	case a.committed():
		h.expect(a, "FulfillmentCancelRefused")
		a.version++
	default:
		h.expect(a, "FulfillmentCancelled")
		a.state, a.version = assignment.StateCancelled, a.version+1
	}
	if a != nil && (len(got) != 1 || got[0].State != string(a.state)) {
		h.t.Fatalf("cancel answered %+v, model %s", got, a.state)
	}
	h.remember(err, func() error {
		out, err := usecases.NewCancelAssignment(h.deps).Execute(context.Background(), cmd)
		if err == nil && out != nil {
			return fmt.Errorf("replayed cancel answered %+v", out)
		}
		return err
	})
}

// replay re-delivers a Kafka message that was processed: it answers nothing and changes nothing.
func (h *svcHarness) replay() {
	if len(h.done) == 0 {
		h.t.Skip("nothing processed yet")
	}
	before := h.store.Assignments()
	snap := h.snapshots(before)
	if err := rapid.SampledFrom(h.done).Draw(h.t, "message")(); err != nil {
		h.t.Fatalf("replay of a processed message: %v", err)
	}
	if after := h.snapshots(h.store.Assignments()); !reflect.DeepEqual(snap, after) {
		h.t.Fatalf("a replay changed the store:\n%v\n%v", snap, after)
	}
}

func (h *svcHarness) snapshots(repo *memory.AssignmentRepository) []assignment.Snapshot {
	out := make([]assignment.Snapshot, 0, len(h.asgs))
	for _, a := range h.asgs {
		got, err := repo.Get(context.Background(), a.id)
		if err != nil {
			h.t.Fatalf("get %s: %v", a.id, err)
		}
		out = append(out, got.Snapshot())
	}
	return out
}

// advance runs the next happy-path command of one assignment, so runs reach the deep states.
func (h *svcHarness) advance() {
	if len(h.asgs) == 0 {
		h.place()
		return
	}
	a := rapid.SampledFrom(h.asgs).Draw(h.t, "advanceOf")
	switch a.state {
	case assignment.StateQueued:
		h.releaseOf(a)
	case assignment.StateReleased:
		if rapid.IntRange(0, 2).Draw(h.t, "vendorRefuses") <= len(a.excluded) { // a second refusal strands it (UNSOURCEABLE)
			h.refuseOf(a, a.releases)
		} else {
			h.lockOf(a, a.releases)
		}
	case assignment.StateLocked:
		h.shipOf(a)
	case assignment.StateShipped:
		for _, tn := range a.tracking {
			if !a.delivered[tn] {
				h.deliverOf(a, tn)
				return
			}
		}
	default:
		h.place()
	}
}

// check compares every modelled assignment with the store and the read side, and the events the
// outbox gained since the last step with the model's, through the real CloudEvents encoder.
func (h *svcHarness) check() {
	q := usecases.NewQueries(h.store.Assignments())
	for _, a := range h.asgs {
		v, err := q.GetAssignment(context.Background(), a.id)
		if err != nil {
			h.t.Fatalf("get %s: %v", a.id, err)
		}
		node := ""
		if v.Candidate != nil {
			node = v.Candidate.NodeID
		} else if len(v.Releases) > 0 {
			node = v.Releases[len(v.Releases)-1].NodeID
		}
		got := svcView{v.State, v.AssignmentVersion, node, len(v.ExcludedNodes), len(v.Releases), strings.Join(v.TrackingNumbers, ",")}
		want := svcView{string(a.state), a.version, a.node, len(a.excluded), a.releases, strings.Join(a.tracking, ",")}
		if a.state == assignment.StateCancelled || a.state == assignment.StateUnsourceable {
			got.node, want.node = "", "" // no candidate; the last release (if any) names the node
		}
		if !reflect.DeepEqual(got, want) {
			h.t.Fatalf("assignment %s = %+v, model %+v", a.id, got, want)
		}
	}
	if _, err := q.GetAssignment(context.Background(), svcUnknown); !errors.Is(err, ports.ErrNotFound) {
		h.t.Fatalf("get of an unknown id: %v", err)
	}
	all, err := q.ListAssignments(context.Background(), repository.AssignmentFilter{Limit: 500})
	if err != nil || len(all) != len(h.asgs) {
		h.t.Fatalf("list = %d assignments (%v), model %d", len(all), err, len(h.asgs))
	}
	h.checkEvents()
}

type svcView struct {
	state    string
	version  int64
	node     string
	excluded int
	releases int
	tracking string
}

func (h *svcHarness) checkEvents() {
	events := h.store.Outbox().Events()[h.published:]
	got := make([]svcEv, 0, len(events))
	for _, e := range events {
		got = append(got, svcEv{name: e.EventName(), subject: e.SubjectID()})
		msg, err := h.enc.Encode(e)
		if err != nil {
			h.t.Fatalf("encode %s: %v", e.EventName(), err)
		}
		ce, err := cloudevents.Decode(msg.Value)
		if err != nil {
			h.t.Fatalf("%s is not a CloudEvent: %v", e.EventName(), err)
		}
		topic := "retailnetwork.order-sourcing.events"
		if svcAnalytics[e.EventName()] {
			topic = "retailnetwork.order-sourcing.analytics"
		}
		if ce.Type() != "com.retailnetwork.commerce.order-sourcing.assignment."+e.EventName() || ce.Subject() != e.SubjectID() ||
			ce.Source() != "/retailnetwork/order-sourcing" || msg.Topic != topic || string(msg.Key) != e.SubjectID() {
			h.t.Fatalf("%s on the wire: type %s subject %s source %s topic %s", e.EventName(), ce.Type(), ce.Subject(), ce.Source(), msg.Topic)
		}
	}
	if len(got) != len(h.want) || (len(got) > 0 && !reflect.DeepEqual(got, h.want)) {
		h.t.Fatalf("published %v, model %v", got, h.want)
	}
	h.published, h.want = h.published+len(events), nil
}

func (h *svcHarness) actions() map[string]func() {
	return map[string]func(){
		"place": h.place, "placeAgain": h.placeAgain, "release": h.release, "refuse": h.refuse, "lock": h.lock,
		"ship": h.ship, "deliver": h.deliver, "cancel": h.cancel, "replay": h.replay,
	}
}

// runSvcModel is an explicit loop of 5 to 80 steps; "advance" takes a third of the draws so a run
// reaches SHIPPED and DELIVERED (five commands deep on one assignment) at rapid's default 100 checks.
func runSvcModel(tt *testing.T, t *rapid.T, cov *svcCoverage) {
	h := newSvcHarness(tt, t, cov)
	acts := h.actions()
	menu := slices.Sorted(func(yield func(string) bool) {
		for k := range acts {
			if !yield(k) {
				return
			}
		}
	})
	acts["advance"] = h.advance
	menu = append(menu, "advance", "advance", "advance", "advance")
	for range rapid.IntRange(5, 80).Draw(t, "steps") {
		name := rapid.SampledFrom(menu).Draw(t, "action")
		acts[name]()
		h.check()
		if cov != nil {
			cov.actions[name]++
			for _, a := range h.asgs {
				cov.states[a.state]++
			}
		}
	}
}

func svcAt(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }

// TestAssignmentServiceModelProp: the use cases over the in-memory adapters agree with the model on
// every answer, every error class, every stored assignment and every published event (count, name,
// subject, CloudEvents type, source and topic); a replayed CloudEvents id changes and publishes nothing.
func TestAssignmentServiceModelProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) { runSvcModel(t, rt, nil) })
}

// TestAssignmentServiceModelPropCoverage: across one run at rapid's default 100 checks every action ran
// and the model reached every non-initial state of an assignment.
func TestAssignmentServiceModelPropCoverage(t *testing.T) {
	cov := &svcCoverage{actions: map[string]int{}, states: map[assignment.State]int{}}
	rapid.Check(t, func(rt *rapid.T) { runSvcModel(t, rt, cov) })
	var missing []string
	for name := range (&svcHarness{}).actions() {
		if cov.actions[name] == 0 {
			missing = append(missing, "action "+name)
		}
	}
	for _, s := range []assignment.State{assignment.StateReleased, assignment.StateLocked, assignment.StateShipped, assignment.StateDelivered,
		assignment.StateUnsourceable, assignment.StateCancelled} {
		if cov.states[s] == 0 {
			missing = append(missing, "state "+string(s))
		}
	}
	if len(missing) > 0 {
		t.Fatalf("generator never reached %v (actions %v, states %v)", missing, cov.actions, cov.states)
	}
}
