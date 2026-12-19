package assignment

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// The model-based test of the FulfillmentAssignment aggregate (ADR 0002, ADR 0015, ADR 0023). The
// harness keeps its own model of one assignment (state enum, version counter, candidate node and cost,
// release outcomes, excluded nodes, cancel request, tracking numbers, merge links) and drives the
// aggregate with every public command, legal and illegal ones alike. After every command it compares
// the verdict (error class, no-op, landing state, one version bump) and every emitted event (name and
// the fields the model knows) with its own prediction, and after every step it checks the invariants
// and that Restore(Snapshot()) round-trips. It never reads the aggregate to decide what to expect.

// pbtCand is what the model remembers of the current candidate: the node and the legacy cost
// (the only fields the drawn candidates vary).
type pbtCand struct {
	node string
	cost int64
}

// pbtEv is one event the model predicts: its name and a digest of the fields the model knows.
type pbtEv struct{ name, detail string }

// pbtExp is the verdict the model expects of one action: a refusal (a sentinel, or any validation
// error), a no-op (accepted, nothing changed) or a landing state with exactly one version bump and
// exactly the listed events.
type pbtExp struct {
	err        error
	validation bool
	noop       bool
	to         State
	events     []pbtEv
}

func pbtRefuse(err error) pbtExp            { return pbtExp{err: err} }
func pbtInvalid() pbtExp                    { return pbtExp{validation: true} }
func pbtNoop() pbtExp                       { return pbtExp{noop: true} }
func pbtTo(s State, events ...pbtEv) pbtExp { return pbtExp{to: s, events: events} }
func pbtE(name string, detail ...string) pbtEv {
	return pbtEv{name: name, detail: strings.Join(detail, "|")}
}
func pbtIDs(ids []ID) string                   { return fmt.Sprint(ids) }
func pbtRel(no int, node string, n int) string { return fmt.Sprintf("%d@%s/%d", no, node, n) }
func pbtReassigned(from, to, why string) pbtEv {
	return pbtE("FulfillmentReassigned", from+">"+to, why)
}
func pbtCancelled(reason string) pbtEv     { return pbtE("FulfillmentCancelled", reason) }
func pbtCancelRefused(reason string) pbtEv { return pbtE("FulfillmentCancelRefused", reason) }
func pbtUnsourceable(reason string) pbtEv  { return pbtE("FulfillmentUnsourceable", reason) }
func pbtLocked(node string, merged []ID) pbtEv {
	return pbtE("FulfillmentLocked", node, pbtIDs(merged))
}
func pbtDecided(rel, carrier string, n int) pbtEv {
	return pbtE("FulfillmentSourcingDecided", rel, carrier, fmt.Sprint(n))
}

// pbtDigest is the model's view of an emitted event: its name and the fields the model predicts.
func pbtDigest(e shared.Event) pbtEv {
	switch e := e.(type) {
	case FulfillmentReassigned:
		return pbtReassigned(e.FromNodeID, e.ToNodeID, e.Reason)
	case FulfillmentReleasedToNode:
		return pbtE(e.EventName(), pbtRel(e.ReleaseNo, e.NodeID, len(e.Members)), e.PromisedDeliverByLatest.Format(time.RFC3339))
	case FulfillmentSourcingDecided:
		return pbtDecided(pbtRel(e.ReleaseNo, e.NodeID, 0), string(e.CarrierAssignmentID), e.ConsolidatedCount)
	case FulfillmentLocked:
		return pbtLocked(e.NodeID+"/"+string(e.ConsolidatedInto), e.MergedAssignmentIDs)
	case FulfillmentUnsourceable:
		return pbtUnsourceable(e.Reason)
	case FulfillmentCancelled:
		return pbtCancelled(e.Reason)
	case FulfillmentCancelRefused:
		return pbtCancelRefused(e.Reason)
	}
	return pbtDigestMore(e)
}

func pbtDigestMore(e shared.Event) pbtEv {
	switch e := e.(type) {
	case FulfillmentConstraintRevised:
		return pbtE(e.EventName(), fmt.Sprint(e.RevisionNo))
	case FulfillmentShipped:
		return pbtE(e.EventName(), e.NodeID, strings.Join(e.TrackingNumbers, ","))
	case FulfillmentCancelRequested:
		return pbtE(e.EventName(), fmt.Sprint(e.ReleaseNo), e.Reason)
	case AssignmentsConsolidated:
		return pbtE(e.EventName(), pbtRel(e.ReleaseNo, e.NodeID, len(e.Members)))
	case AssignmentsDeconsolidated:
		return pbtE(e.EventName(), fmt.Sprint(e.ReleaseNo), e.Reason, string(e.TriggerAssignmentID), pbtIDs(e.MemberAssignmentIDs))
	case FulfillmentReleaseWithdrawn:
		return pbtE(e.EventName(), fmt.Sprint(e.ReleaseNo), e.Reason)
	}
	return pbtE(e.EventName())
}

const pbtKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// pbtAssignment is the oracle for one FulfillmentAssignment: the lifecycle the model says the aggregate
// must follow, the legal source states of every command, the error class of each refusal and the
// events of each accepted change.
type pbtAssignment struct {
	a        *Assignment
	cov      *modelCoverage
	now      time.Time
	deadline time.Time
	revNo    int
	keyed    bool // the group carries a consolidationKey (it may merge)

	state      State
	version    int64
	cand       *pbtCand
	releaseAt  time.Time
	releases   []Outcome // outcome of every release, in order
	relNodes   []string  // node of every release, in order
	excluded   map[string]bool
	cancelReq  int // 0 none, 1 pending, 2 answered
	reqAt      time.Time
	reqReason  string
	tracking   []string
	delivered  map[string]bool
	pickup     string
	lockedNode string
	carrierOf  ID   // a follower's carrier, "" otherwise
	members    []ID // a carrier's followers, ascending
	good       bool // advance mode: every payload is valid
}

var pbtNodes = []string{"n1", "n2", "n3"}

func newPbtAssignment(t *rapid.T, cov *modelCoverage) *pbtAssignment {
	h := &pbtAssignment{now: t0, deadline: deadline, excluded: map[string]bool{}, delivered: map[string]bool{}, cov: cov}
	h.keyed = rapid.Bool().Draw(t, "keyed")
	h.good = true
	best := h.drawBest(t, "initial", false)
	h.good = false
	h.releaseAt = at(2)
	in := newInput()
	if h.keyed {
		in.ConsolidationKey = pbtKey
	}
	a, events, err := Queue(in, best, h.releaseAt, h.now)
	if err != nil {
		t.Fatalf("Queue: %v", err)
	}
	if got := eventNames(events); !reflect.DeepEqual(got, []string{"FulfillmentQueued"}) || events[0].AggregateVersion() != 1 {
		t.Fatalf("Queue raised %v", got)
	}
	h.a, h.state, h.version = a, StateQueued, 1
	h.cand = &pbtCand{node: best.NodeID, cost: best.Cost}
	return h
}

func (h *pbtAssignment) tick(t *rapid.T) time.Time {
	h.now = h.now.Add(time.Duration(rapid.IntRange(1, 90).Draw(t, "dtMin")) * time.Minute)
	return h.now
}

func (h *pbtAssignment) pick(t *rapid.T, label string, kinds ...string) string {
	if h.good {
		return kinds[0]
	}
	return rapid.SampledFrom(kinds).Draw(t, label)
}

// drawBest draws a candidate; late ones break the promise, and in good mode the node is not excluded
// and the candidate meets the deadline.
func (h *pbtAssignment) drawBest(t *rapid.T, label string, allowNil bool) *Candidate {
	kind := h.pick(t, label+"Kind", "ok", "ok", "ok", "late", "nil")
	if kind == "nil" && !allowNil {
		kind = "ok"
	}
	if h.good && allowNil && rapid.IntRange(0, 5).Draw(t, label+"None") == 0 {
		kind = "nil" // the happy path also runs out of candidates now and then (UNSOURCEABLE)
	}
	if kind == "nil" {
		return nil
	}
	node := rapid.SampledFrom(pbtNodes).Draw(t, label+"Node")
	if h.good && h.excluded[node] {
		node = h.firstFree()
	}
	c := cand(node)
	c.Cost = int64(rapid.IntRange(1, 2).Draw(t, label+"Cost")) * 100
	c.ETA = h.deadline.Add(-time.Hour)
	if kind == "late" {
		c.ETA = h.deadline.Add(time.Hour)
	}
	return c
}

func (h *pbtAssignment) firstFree() string {
	for _, n := range pbtNodes {
		if !h.excluded[n] {
			return n
		}
	}
	return pbtNodes[0]
}

// nextFree moves a good-mode candidate off the node that is refusing it: the next node neither
// excluded nor refusing, or nil (no candidate left) when there is none.
func (h *pbtAssignment) nextFree(c *Candidate) *Candidate {
	for _, n := range pbtNodes {
		if !h.excluded[n] && n != h.cand.node {
			c.NodeID, c.PickupDepartureID = n, "dep-"+n
			return c
		}
	}
	return nil
}

// candErr is the model's verdict on a candidate: excluded node first, then a late ETA.
func (h *pbtAssignment) candErr(c *Candidate) error {
	switch {
	case h.excluded[c.NodeID]:
		return ErrNodeExcluded
	case c.ETA.After(h.deadline):
		return ErrCandidateBreaksPromise
	}
	return nil
}

// movable is the model of guardMovable: nil only in QUEUED.
func (h *pbtAssignment) movable() error {
	switch h.state {
	case StateQueued:
		return nil
	case StateReleased:
		return ErrReleaseInFlight
	case StateLocked, StateShipped, StateDelivered:
		return ErrAssignmentLocked
	}
	return shared.ErrIllegalTransition
}

func (h *pbtAssignment) committed() bool {
	return h.state == StateLocked || h.state == StateShipped || h.state == StateDelivered
}

func (h *pbtAssignment) merged() bool { return h.carrierOf != "" || len(h.members) > 0 }

func (h *pbtAssignment) pendingNo() int {
	if h.state == StateReleased && len(h.releases) > 0 && h.releases[len(h.releases)-1] == OutcomePending {
		return len(h.releases)
	}
	return 0
}

// mergedIDs is the carrier first, then its followers (the member list of a deconsolidation).
func (h *pbtAssignment) mergedIDs() []ID {
	if len(h.members) == 0 {
		return nil
	}
	return append([]ID{"asg-1"}, h.members...)
}

// sortedMerged is every merged id of a carrier, carrier included, ascending (nil otherwise).
func (h *pbtAssignment) sortedMerged() []ID {
	if len(h.members) == 0 {
		return nil
	}
	return slices.Sorted(slices.Values(h.mergedIDs()))
}

// releaseNo draws the release number of an outcome: the last release, or one that never existed.
func (h *pbtAssignment) releaseNo(t *rapid.T) int {
	no := len(h.releases)
	if h.pick(t, "no", "last", "last", "stale") == "stale" {
		no++
	}
	return no
}

// run executes op and checks the verdict against exp. A refusal leaves the aggregate exactly as it
// was; a no-op too; an accepted change lands in exp.to with one version bump and exactly the
// predicted events, each stamped with the new version and the assignment id.
func (h *pbtAssignment) run(t *rapid.T, name string, exp pbtExp, op func() ([]shared.Event, error)) bool {
	before := h.a.Snapshot()
	events, err := op()
	if exp.err != nil || exp.validation || exp.noop {
		h.checkRefusedOrNoop(t, name, exp, events, err)
		h.unchanged(t, name, before)
		return false
	}
	if err != nil {
		t.Fatalf("%s from %s: unexpected %v", name, h.state, err)
	}
	got := make([]pbtEv, 0, len(events))
	for _, e := range events {
		got = append(got, pbtDigest(e))
	}
	if len(got) != len(exp.events) || (len(got) > 0 && !reflect.DeepEqual(got, exp.events)) {
		t.Fatalf("%s from %s: events %v, model %v", name, h.state, got, exp.events)
	}
	h.version++
	h.state = exp.to
	for _, e := range events {
		if e.AggregateVersion() != h.version || e.SubjectID() != "asg-1" || e.Entity() != "assignment" {
			t.Fatalf("%s: event %s has version %d for subject %s, aggregate is at %d", name, e.EventName(), e.AggregateVersion(), e.SubjectID(), h.version)
		}
	}
	h.cov.ran("ok:" + name)
	return true
}

func (h *pbtAssignment) checkRefusedOrNoop(t *rapid.T, name string, exp pbtExp, events []shared.Event, err error) {
	switch {
	case exp.err != nil && (!errors.Is(err, exp.err) || events != nil):
		t.Fatalf("%s from %s: got %v (%d events), want %v", name, h.state, err, len(events), exp.err)
	case exp.validation && (!errors.Is(err, shared.ErrValidation) || events != nil):
		t.Fatalf("%s from %s: got %v (%d events), want a validation error", name, h.state, err, len(events))
	case exp.noop && (err != nil || len(events) != 0):
		t.Fatalf("%s from %s: got %v (%d events), want an accepted no-op", name, h.state, err, len(events))
	}
}

// pbtSame compares two snapshots by value: a rolled-back slice may be empty where it was nil, which is
// the same state.
func pbtSame(a, b Snapshot) bool {
	norm := func(s Snapshot) Snapshot {
		s.Lines, s.Releases, s.ExcludedNodes = pbtNilIfEmpty(s.Lines), pbtNilIfEmpty(s.Releases), pbtNilIfEmpty(s.ExcludedNodes)
		s.TrackingNumbers, s.Delivered, s.Members = pbtNilIfEmpty(s.TrackingNumbers), pbtNilIfEmpty(s.Delivered), pbtNilIfEmpty(s.Members)
		if s.Candidate != nil {
			c := *s.Candidate
			c.Legs = pbtNilIfEmpty(c.Legs)
			s.Candidate = &c
		}
		return s
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

func pbtNilIfEmpty[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	return s
}

func (h *pbtAssignment) unchanged(t *rapid.T, name string, before Snapshot) {
	if after := h.a.Snapshot(); !pbtSame(before, after) {
		t.Fatalf("%s from %s was refused (or a no-op) but changed the aggregate:\nbefore %+v\nafter  %+v", name, h.state, before, after)
	}
}

// labels are the coverage labels of the model's current state.
func (h *pbtAssignment) labels() []string {
	out := []string{string(h.state)}
	switch {
	case len(h.members) > 0:
		out = append(out, "carrier/"+string(h.state))
	case h.carrierOf != "":
		out = append(out, "follower/"+string(h.state))
	}
	if h.cancelReq == 1 {
		out = append(out, "cancelPending")
	}
	return out
}

// actions is every command of the aggregate (the read side is the "check" step after each action).
func (h *pbtAssignment) actions() map[string]func(*rapid.T) {
	return map[string]func(*rapid.T){
		"reoptimise": h.reoptimise, "release": h.release, "refuse": h.refuse, "lock": h.lock, "ship": h.ship,
		"deliver": h.deliver, "cancel": h.cancel, "requestCancel": h.requestCancel, "answerStaleCancel": h.answerStaleCancel,
		"refuseCancel": h.refuseCancel, "revise": h.revise, "movePickup": h.movePickup,
		"grantRequestedCancel": h.grantRequestedCancel, "denyRequestedCancel": h.denyRequestedCancel,
		"releaseConsolidated": h.releaseConsolidated, "releaseAsFollower": h.releaseAsFollower,
		"lockFollower": h.lockFollower, "requeue": h.requeue,
	}
}

// runPbtModel is an explicit loop of 5 to 80 steps over a weighted menu: every command once, plus
// "advance" (the next happy-path command with valid payloads) for half of the draws, so runs reach
// the deep states (SHIPPED, DELIVERED, a merged lock) that a uniform t.Repeat over 18 commands rarely
// gets to at rapid's default 100 checks. check runs after every step.
func runPbtModel(t *rapid.T, cov *modelCoverage) {
	h := newPbtAssignment(t, cov)
	acts := h.actions()
	menu := slices.Sorted(func(yield func(string) bool) {
		for k := range acts {
			if !yield(k) {
				return
			}
		}
	})
	for _, name := range menu {
		cov.declare(name)
	}
	acts["advance"] = h.advance
	for range len(menu) {
		menu = append(menu, "advance")
	}
	steps := rapid.IntRange(5, 80).Draw(t, "steps")
	for range steps {
		name := rapid.SampledFrom(menu).Draw(t, "action")
		acts[name](t)
		cov.ran(name)
		h.check(t)
		cov.reached(h.labels)
	}
}

// TestAssignmentLifecycleProp drives one assignment through random commands with good and bad
// payloads and checks it against the model: a command is legal only from its documented source states
// and a refusal carries the documented error class, in the documented order; a refused command (and an
// accepted no-op) changes nothing, a refusal that touched the aggregate part-way rolls back whole; an
// accepted command lands in the documented state with exactly one version bump and exactly the events
// the model predicts (names, nodes, reasons, release numbers, members), stamped with the new version;
// the node never changes after LOCKED; at most one release is pending; and after every step the
// aggregate's snapshot is loadable by Restore and round-trips. Merge commands (carrier and follower)
// and the vendor's cancel answers are part of the command set.
func TestAssignmentLifecycleProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runPbtModel(t, nil) })
}

// TestAssignmentLifecyclePropCoverage: across three runs at rapid's default 100 checks every command ran
// and was accepted at least once, and the model reached every state, a merged carrier and follower in
// RELEASED and LOCKED, and a pending cancel request.
func TestAssignmentLifecyclePropCoverage(t *testing.T) {
	cov := newModelCoverage()
	// Three rounds of rapid's default 100 checks: the vendor's answers to a pending cancel request sit
	// four commands deep and one round reaches each of them in only about 95% of the runs.
	for range 3 {
		rapid.Check(t, func(t *rapid.T) { runPbtModel(t, cov) })
	}
	var accepted []string
	for name := range (&pbtAssignment{}).actions() {
		accepted = append(accepted, "ok:"+name)
	}
	for _, name := range accepted {
		cov.declare(name)
	}
	cov.require(t, string(StateReleased), string(StateLocked), string(StateShipped), string(StateDelivered),
		string(StateUnsourceable), string(StateCancelled), "carrier/RELEASED", "follower/RELEASED", "carrier/LOCKED",
		"follower/LOCKED", "cancelPending")
}
