package assignment

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// pbtCand is what the model remembers of the current candidate: the node and the legacy cost
// (the only fields the drawn candidates vary).
type pbtCand struct {
	node string
	cost int64
}

// pbtExp is the verdict the model expects of one action: a refusal (a sentinel, or any validation
// error), a no-op (accepted, nothing changed) or a landing state with exactly one version bump.
type pbtExp struct {
	err        error
	validation bool
	noop       bool
	silent     bool // accepted and changed, but raises no event (MovePickup)
	to         State
}

func pbtRefuse(err error) pbtExp { return pbtExp{err: err} }
func pbtInvalid() pbtExp         { return pbtExp{validation: true} }
func pbtNoop() pbtExp            { return pbtExp{noop: true} }

// pbtAssignment is the oracle for one FulfillmentAssignment (ADR 0002): the lifecycle the model says
// the aggregate must follow, the legal source states of every command and the error class of each
// refusal. It never reads the aggregate to decide what to expect; check() compares the two after
// every step. Merge (consolidation) commands are out of scope: the assignment is never merged.
type pbtAssignment struct {
	a        *Assignment
	now      time.Time
	deadline time.Time
	revNo    int

	state      State
	version    int64
	cand       *pbtCand
	releaseAt  time.Time
	releases   []Outcome // outcome of every release, in order
	excluded   map[string]bool
	cancelReq  int // 0 none, 1 pending, 2 answered
	tracking   []string
	delivered  map[string]bool
	pickup     string
	lockedNode string
	good       bool // advance mode: every payload is valid
}

var pbtNodes = []string{"n1", "n2", "n3"}

func newPbtAssignment(t *rapid.T) *pbtAssignment {
	h := &pbtAssignment{now: t0, deadline: deadline, excluded: map[string]bool{}, delivered: map[string]bool{}}
	h.good = true
	best := h.drawBest(t, "initial", false)
	h.good = false
	h.releaseAt = at(2)
	a, _, err := Queue(newInput(), best, h.releaseAt, h.now)
	if err != nil {
		t.Fatalf("Queue: %v", err)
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

// drawBest draws a candidate; late ones break the promise, and in good mode the node is the first
// one that is not excluded and the candidate meets the deadline.
func (h *pbtAssignment) drawBest(t *rapid.T, label string, allowNil bool) *Candidate {
	kind := h.pick(t, label+"Kind", "ok", "ok", "ok", "late", "nil")
	if kind == "nil" && !allowNil {
		kind = "ok"
	}
	if kind == "nil" {
		return nil
	}
	node := rapid.SampledFrom(pbtNodes).Draw(t, label+"Node")
	if h.good {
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

func (h *pbtAssignment) pendingNo() int {
	if h.state == StateReleased && len(h.releases) > 0 && h.releases[len(h.releases)-1] == OutcomePending {
		return len(h.releases)
	}
	return 0
}

// run executes op and checks the verdict against exp. A refusal leaves the aggregate exactly as it was;
// a no-op too; an accepted change lands in exp.to with one version bump and events stamped with it.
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
	if (len(events) == 0) != exp.silent {
		t.Fatalf("%s from %s: %d events, silent=%v", name, h.state, len(events), exp.silent)
	}
	h.version++
	h.state = exp.to
	for _, e := range events {
		if e.AggregateVersion() != h.version || e.SubjectID() != string(h.a.ID()) {
			t.Fatalf("%s: event %s has version %d for subject %s, aggregate is at %d", name, e.EventName(), e.AggregateVersion(), e.SubjectID(), h.version)
		}
	}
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

func pbtSameRelease(old, next, now time.Time) bool {
	return old.Equal(next) || (!old.After(now) && !next.After(now))
}

func (h *pbtAssignment) reoptimise(t *rapid.T) {
	best := h.drawBest(t, "best", true)
	ver := []int64{0, h.version, h.version + 1}[rapid.IntRange(0, 2).Draw(t, "ver")]
	releaseAt := h.now.Add(time.Duration(rapid.IntRange(-3, 6).Draw(t, "releaseInH")) * time.Hour)
	now := h.tick(t)
	var exp pbtExp
	switch {
	case h.movable() != nil:
		exp = pbtRefuse(h.movable())
	case ver != 0 && ver != h.version:
		exp = pbtRefuse(ErrStaleAssignmentVersion)
	case best == nil:
		exp = pbtExp{to: StateUnsourceable}
	case h.candErr(best) != nil:
		exp = pbtRefuse(h.candErr(best))
	case h.cand.node == best.NodeID && h.cand.cost == best.Cost && pbtSameRelease(h.releaseAt, releaseAt, now):
		exp = pbtNoop()
	default:
		// a move to another node raises FulfillmentReassigned; a new cost or release point on the
		// same node is saved (version bump) without an event (see Observations in PBT.md)
		exp = pbtExp{to: StateQueued, silent: h.cand.node == best.NodeID}
	}
	if h.run(t, "reoptimise", exp, func() ([]shared.Event, error) { return h.a.Reoptimise(best, releaseAt, ver, now) }) {
		h.cand, h.releaseAt = nil, time.Time{}
		if best != nil {
			h.cand, h.releaseAt = &pbtCand{node: best.NodeID, cost: best.Cost}, releaseAt
		}
	}
}

// releaseInput draws the lines and facts of a release; refusals are validation errors.
func (h *pbtAssignment) releaseInput(t *rapid.T) ([]Line, SourcingFacts, bool) {
	lines, facts, good := releaseLines(), facts(), true
	switch h.pick(t, "releaseInput", "good", "good", "noListing", "qty", "fewer", "facts") {
	case "noListing":
		lines[0].ListingID, good = "", false
	case "qty":
		lines[1].Quantity, good = 9, false
	case "fewer":
		lines, good = lines[:1], false
	case "facts":
		facts.CandidateCount, good = 0, false
	}
	return lines, facts, good
}

func (h *pbtAssignment) release(t *rapid.T) {
	best := h.drawBest(t, "best", true)
	lines, fcts, goodInput := h.releaseInput(t)
	now := h.tick(t)
	var exp pbtExp
	switch {
	case h.movable() != nil:
		exp = pbtRefuse(h.movable())
	case best == nil:
		exp = pbtExp{to: StateUnsourceable}
	case h.candErr(best) != nil:
		exp = pbtRefuse(h.candErr(best))
	case !goodInput:
		exp = pbtInvalid()
	default:
		exp = pbtExp{to: StateReleased}
	}
	if h.run(t, "release", exp, func() ([]shared.Event, error) { return h.a.Release(best, lines, fcts, now) }) {
		h.releaseAt = time.Time{}
		if best == nil {
			h.cand = nil
			return
		}
		h.cand = &pbtCand{node: best.NodeID, cost: best.Cost}
		h.releases = append(h.releases, OutcomePending)
	}
}

// refuseExp is the model's verdict on RefuseRelease: locked first, then the payload, then the pending
// release, then (with a cancel request pending) the cancel, then the next candidate.
func (h *pbtAssignment) refuseExp(outcome Outcome, reason string, no int, best *Candidate) pbtExp {
	reasonOK := reason == "" || shared.ValidTextN(reason, MaxReason)
	switch {
	case h.committed():
		return pbtRefuse(ErrAssignmentLocked)
	case outcome != OutcomeRejected && outcome != OutcomeExpired, !reasonOK:
		return pbtInvalid()
	case h.pendingNo() == 0 || h.pendingNo() != no:
		return pbtRefuse(ErrReleaseNotPending)
	case h.cancelReq == 1:
		return pbtExp{to: StateCancelled}
	case best == nil:
		return pbtExp{to: StateUnsourceable}
	}
	// the refused node is excluded BEFORE the candidate is checked: a refusal that fails here rolls back whole
	switch {
	case h.excluded[best.NodeID] || best.NodeID == h.cand.node:
		return pbtRefuse(ErrNodeExcluded)
	case best.ETA.After(h.deadline):
		return pbtRefuse(ErrCandidateBreaksPromise)
	}
	return pbtExp{to: StateQueued}
}

func (h *pbtAssignment) refuse(t *rapid.T) {
	outcome := Outcome(h.pick(t, "outcome", string(OutcomeRejected), string(OutcomeExpired), string(OutcomeAccepted), "BOGUS"))
	reason := h.pick(t, "reasonCode", "OUT_OF_STOCK", "", " padded ", "bad\x01")
	no := len(h.releases)
	if h.pick(t, "no", "last", "last", "stale") == "stale" {
		no++
	}
	best := h.drawBest(t, "best", true)
	releaseAt := h.now.Add(time.Duration(rapid.IntRange(0, 6).Draw(t, "releaseInH")) * time.Hour)
	now := h.tick(t)
	refused := h.cand // the pending release is to the candidate node
	exp := h.refuseExp(outcome, reason, no, best)
	if h.run(t, "refuse", exp, func() ([]shared.Event, error) {
		return h.a.RefuseRelease(no, outcome, reason, best, releaseAt, now)
	}) {
		h.releases[len(h.releases)-1] = outcome
		if exp.to == StateCancelled { // a refusal that answers a pending cancel request cancels instead of excluding
			h.cancelReq, h.cand, h.releaseAt = 2, nil, time.Time{}
			return
		}
		h.excluded[refused.node] = true
		h.cand, h.releaseAt = nil, time.Time{}
		if exp.to == StateQueued {
			h.cand, h.releaseAt = &pbtCand{node: best.NodeID, cost: best.Cost}, releaseAt
		}
	}
}

func (h *pbtAssignment) lock(t *rapid.T) {
	no := len(h.releases)
	if h.pick(t, "no", "last", "last", "stale") == "stale" {
		no++
	}
	now := h.tick(t)
	var exp pbtExp
	switch {
	case h.committed() && len(h.releases) > 0 && no == len(h.releases) && h.releases[no-1] == OutcomeAccepted:
		exp = pbtNoop()
	case h.committed():
		exp = pbtRefuse(ErrAssignmentLocked)
	case h.state == StateCancelled:
		exp = pbtRefuse(shared.ErrIllegalTransition)
	case h.pendingNo() == 0 || h.pendingNo() != no:
		exp = pbtRefuse(ErrReleaseNotPending)
	default:
		exp = pbtExp{to: StateLocked}
	}
	if h.run(t, "lock", exp, func() ([]shared.Event, error) { return h.a.Lock(no, now, now) }) {
		h.releases[len(h.releases)-1] = OutcomeAccepted
		h.lockedNode, h.pickup = h.cand.node, "dep-"+h.cand.node
		if h.cancelReq == 1 {
			h.cancelReq = 2
		}
	}
}

func (h *pbtAssignment) ship(t *rapid.T) {
	n := rapid.IntRange(1, 3).Draw(t, "packages")
	nos := make([]string, n)
	for i := range nos {
		nos[i] = "trk-" + strconv.Itoa(len(h.tracking)+i+1)
	}
	// A repeated number is not drawn: MarkShipped accepts it but the group could then never be fully
	// delivered (each number is remembered once); see the Observations in PBT.md.
	switch h.pick(t, "trackingKind", "good", "good", "none", "blank") {
	case "none":
		nos = nil
	case "blank":
		nos[0] = " "
	}
	valid := len(nos) >= 1 && !slices.Contains(nos, " ")
	now := h.tick(t)
	var exp pbtExp
	switch {
	case h.state == StateShipped || h.state == StateDelivered:
		exp = pbtNoop()
	case h.state != StateLocked:
		exp = pbtRefuse(shared.ErrIllegalTransition)
	case !valid:
		exp = pbtInvalid()
	default:
		exp = pbtExp{to: StateShipped}
	}
	if h.run(t, "ship", exp, func() ([]shared.Event, error) { return h.a.MarkShipped(nos, now, now) }) {
		h.tracking = slices.Clone(nos)
	}
}

func (h *pbtAssignment) deliver(t *rapid.T) {
	tn := "trk-unknown"
	if len(h.tracking) > 0 && h.pick(t, "tn", "known", "known", "unknown") == "known" {
		tn = rapid.SampledFrom(h.tracking).Draw(t, "knownTn")
	}
	if h.good && len(h.tracking) > 0 {
		tn = h.tracking[0]
		for _, x := range h.tracking {
			if !h.delivered[x] {
				tn = x
				break
			}
		}
	}
	now := h.tick(t)
	known := slices.Contains(h.tracking, tn)
	var exp pbtExp
	switch {
	case h.state == StateDelivered:
		exp = pbtNoop()
	case h.state != StateShipped:
		exp = pbtRefuse(shared.ErrIllegalTransition)
	case !known:
		exp = pbtInvalid()
	case h.delivered[tn]:
		exp = pbtNoop()
	case len(h.delivered)+1 < len(h.tracking):
		exp = pbtExp{to: StateShipped, silent: true}
	default:
		exp = pbtExp{to: StateDelivered}
	}
	if h.run(t, "deliver", exp, func() ([]shared.Event, error) { return h.a.MarkDelivered(tn, now, now) }) {
		h.delivered[tn] = true
	}
}

func (h *pbtAssignment) cancel(t *rapid.T) {
	reason := h.pick(t, "reason", "customer request", "", " ")
	now := h.tick(t)
	var exp pbtExp
	switch {
	case h.state == StateCancelled:
		exp = pbtNoop()
	case h.committed():
		exp = pbtRefuse(ErrCancelAfterLock)
	case !shared.ValidTextN(reason, MaxReason):
		exp = pbtInvalid()
	default:
		exp = pbtExp{to: StateCancelled}
	}
	if h.run(t, "cancel", exp, func() ([]shared.Event, error) { return h.a.Cancel(reason, now) }) {
		h.cand, h.releaseAt = nil, time.Time{}
		if h.cancelReq == 1 {
			h.cancelReq = 2
		}
	}
}

func (h *pbtAssignment) requestCancel(t *rapid.T) {
	reason := h.pick(t, "reason", "customer request", "", " ")
	now := h.tick(t)
	var exp pbtExp
	switch {
	case h.state != StateReleased:
		exp = pbtRefuse(shared.ErrIllegalTransition)
	case h.cancelReq == 1:
		exp = pbtNoop()
	case !shared.ValidTextN(reason, MaxReason):
		exp = pbtInvalid()
	default:
		exp = pbtExp{to: StateReleased}
	}
	if h.run(t, "requestCancel", exp, func() ([]shared.Event, error) { return h.a.RequestCancel(reason, now) }) {
		h.cancelReq = 1
	}
}

func (h *pbtAssignment) answerStaleCancel(t *rapid.T) {
	before := h.now.Add(time.Duration(rapid.IntRange(-2, 2).Draw(t, "beforeH")) * time.Hour)
	now := h.tick(t)
	exp := pbtNoop()
	if h.cancelReq == 1 && !h.a.CancelRequest().RequestedAt.After(before) {
		exp = pbtExp{to: StateCancelled}
	}
	if h.run(t, "answerStaleCancel", exp, func() ([]shared.Event, error) { return h.a.AnswerStaleCancel(before, now) }) {
		h.cancelReq, h.cand, h.releaseAt = 2, nil, time.Time{}
	}
}

func (h *pbtAssignment) refuseCancel(t *rapid.T) {
	now := h.tick(t)
	exp := pbtRefuse(shared.ErrIllegalTransition)
	if h.committed() {
		exp = pbtExp{to: h.state}
	}
	h.run(t, "refuseCancel", exp, func() ([]shared.Event, error) { return h.a.RefuseCancel(now) })
}

func (h *pbtAssignment) revise(t *rapid.T) {
	rev := Revision{RevisionNo: h.revNo + rapid.IntRange(-1, 2).Draw(t, "revDelta")}
	if h.good {
		rev.RevisionNo = h.revNo + 1
	}
	rev.DeliverByLatest = h.deadline.Add(time.Duration(rapid.IntRange(-6, 12).Draw(t, "deadlineShiftH")) * time.Hour)
	switch h.pick(t, "earliest", "none", "ok", "after") {
	case "ok":
		rev.DeliverByEarliest = rev.DeliverByLatest.Add(-time.Hour)
	case "after":
		rev.DeliverByEarliest = rev.DeliverByLatest.Add(time.Hour)
	}
	// the candidate is drawn against the NEW deadline
	oldDeadline := h.deadline
	h.deadline = rev.DeliverByLatest
	best := h.drawBest(t, "best", true)
	h.deadline = oldDeadline
	now := h.tick(t)
	releaseAt := h.now.Add(time.Duration(rapid.IntRange(0, 6).Draw(t, "releaseInH")) * time.Hour)
	invalidPromise := rev.DeliverByEarliest.After(rev.DeliverByLatest)
	prev := h.state
	checked := prev == StateQueued || prev == StateUnsourceable
	var exp pbtExp
	switch {
	case h.state == StateDelivered || h.state == StateCancelled:
		exp = pbtRefuse(shared.ErrIllegalTransition)
	case rev.RevisionNo <= h.revNo:
		exp = pbtRefuse(ErrStaleRevision)
	case invalidPromise:
		exp = pbtInvalid()
	case checked && best != nil && best.ETA.After(rev.DeliverByLatest):
		exp = pbtRefuse(ErrCandidateBreaksPromise)
	default:
		exp = pbtExp{to: pbtAfterRevise(prev, best)}
	}
	if h.run(t, "revise", exp, func() ([]shared.Event, error) { return h.a.ApplyRevisedPromise(rev, best, releaseAt, now) }) {
		h.revNo, h.deadline, h.excluded = rev.RevisionNo, rev.DeliverByLatest, map[string]bool{}
		h.reapplyModel(prev, best, releaseAt)
	}
}

// pbtAfterRevise is where a revised promise leaves an assignment that was in prev: a candidate revives
// an UNSOURCEABLE one, none strands a QUEUED one, every other state keeps its state.
func pbtAfterRevise(prev State, best *Candidate) State {
	switch {
	case prev == StateUnsourceable && best != nil:
		return StateQueued
	case prev == StateQueued && best == nil:
		return StateUnsourceable
	}
	return prev
}

func (h *pbtAssignment) reapplyModel(prev State, best *Candidate, releaseAt time.Time) {
	switch {
	case prev != StateQueued && prev != StateUnsourceable:
		return
	case best == nil:
		h.cand, h.releaseAt = nil, time.Time{}
	default:
		h.cand, h.releaseAt = &pbtCand{node: best.NodeID, cost: best.Cost}, releaseAt
	}
}

func (h *pbtAssignment) movePickup(t *rapid.T) {
	to := h.pick(t, "to", "dep-n2", "dep-n1", "dep-n3", "bad id!")
	from := h.pick(t, "from", "", "dep-n1", "dep-n2", "bad id!")
	if h.good {
		from = ""
	}
	now := h.tick(t)
	var exp pbtExp
	switch {
	case h.state != StateLocked:
		exp = pbtRefuse(shared.ErrIllegalTransition)
	case !shared.ValidID(to) || (from != "" && !shared.ValidID(from)):
		exp = pbtInvalid()
	case to == h.pickup || (from != "" && from != h.pickup):
		exp = pbtNoop()
	default:
		exp = pbtExp{to: StateLocked, silent: true}
	}
	if h.run(t, "movePickup", exp, func() ([]shared.Event, error) { return nil, h.a.MovePickup(from, to, now) }) {
		h.pickup = to
	}
}

// advance performs the next happy-path step for the current state with valid payloads, so runs reach
// the deep states (LOCKED, SHIPPED, DELIVERED) that uniformly random commands rarely get to.
func (h *pbtAssignment) advance(t *rapid.T) {
	next := map[State]func(*rapid.T){
		StateQueued: h.release, StateReleased: h.lock, StateLocked: h.ship, StateShipped: h.deliver, StateUnsourceable: h.revise,
	}
	step, ok := next[h.state]
	if !ok {
		return
	}
	h.good = true
	defer func() { h.good = false }()
	step(t)
}

// check compares the aggregate with the model and asserts the invariants of the model (ADR 0002).
func (h *pbtAssignment) check(t *rapid.T) {
	a := h.a
	if a.State() != h.state || a.Version() != h.version {
		t.Fatalf("aggregate is %s/v%d, model says %s/v%d", a.State(), a.Version(), h.state, h.version)
	}
	s := a.Snapshot()
	h.checkCandidate(t, s)
	h.checkReleases(t, s)
	if s.Promise.RevisionNo != h.revNo || !s.Promise.DeliverByLatest.Equal(h.deadline) {
		t.Fatalf("promise = %+v, model revision %d deadline %s", s.Promise, h.revNo, h.deadline)
	}
	if got := len(s.ExcludedNodes); got != len(h.excluded) {
		t.Fatalf("excluded nodes = %v, model %v", s.ExcludedNodes, h.excluded)
	}
	for _, e := range s.ExcludedNodes {
		if !h.excluded[e.NodeID] {
			t.Fatalf("node %s is excluded but the model does not know it", e.NodeID)
		}
	}
	if h.committed() && (s.Candidate.NodeID != h.lockedNode || s.Releases[len(s.Releases)-1].NodeID != h.lockedNode) {
		t.Fatalf("the node changed after LOCKED: candidate %s, last release %s, locked on %s", s.Candidate.NodeID, s.Releases[len(s.Releases)-1].NodeID, h.lockedNode)
	}
	// The persisted form is always loadable and round-trips (a reachable state Restore refuses is a bug).
	back, err := Restore(s)
	if err != nil {
		t.Fatalf("Restore refuses the snapshot of a reachable %s assignment: %v\n%+v", h.state, err, s)
	}
	if !pbtSame(back.Snapshot(), s) {
		t.Fatalf("Restore(Snapshot()) differs:\n%+v\n%+v", s, back.Snapshot())
	}
}

func (h *pbtAssignment) checkCandidate(t *rapid.T, s Snapshot) {
	if (s.Candidate == nil) != (h.cand == nil) {
		t.Fatalf("candidate = %+v, model %+v", s.Candidate, h.cand)
	}
	if s.Candidate == nil {
		return
	}
	if s.Candidate.NodeID != h.cand.node || s.Candidate.Cost != h.cand.cost {
		t.Fatalf("candidate = %s/%d, model %+v", s.Candidate.NodeID, s.Candidate.Cost, h.cand)
	}
	if h.state == StateQueued {
		if s.Candidate.ETA.After(s.Promise.DeliverByLatest) || h.excluded[s.Candidate.NodeID] || !s.ReleaseAt.Equal(h.releaseAt) {
			t.Fatalf("a QUEUED candidate must meet the promise, avoid excluded nodes and keep its releaseAt: %+v", s)
		}
	}
}

func (h *pbtAssignment) checkReleases(t *rapid.T, s Snapshot) {
	if len(s.Releases) != len(h.releases) {
		t.Fatalf("%d releases, model %d", len(s.Releases), len(h.releases))
	}
	pending := 0
	for i, r := range s.Releases {
		if r.No != i+1 || r.Outcome != h.releases[i] {
			t.Fatalf("release %d = %+v, model outcome %s", i+1, r, h.releases[i])
		}
		if r.Outcome == OutcomePending {
			pending++
		}
	}
	if pending > 1 {
		t.Fatalf("%d releases are PENDING: at most one", pending)
	}
	if h.cancelReq != 0 && !s.CancelRequest.Answered == (h.cancelReq == 2) {
		t.Fatalf("cancel request = %+v, model %d", s.CancelRequest, h.cancelReq)
	}
}

// TestAssignmentLifecycleProp drives one assignment through random commands with good and bad
// payloads and checks it against the model: a command is legal only from its documented source states
// and a refusal carries the documented error class, in the documented order; a refused command (and an
// accepted no-op) changes nothing, a refusal that touched the aggregate part-way rolls back whole; an
// accepted command lands in the documented state with exactly one version bump and events stamped with
// it; the node never changes after LOCKED; at most one release is pending; and after every step the
// aggregate's snapshot is loadable by Restore and round-trips.
func TestAssignmentLifecycleProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		h := newPbtAssignment(t)
		t.Repeat(map[string]func(*rapid.T){
			"reoptimise": h.reoptimise, "release": h.release, "refuse": h.refuse, "lock": h.lock, "ship": h.ship,
			"deliver": h.deliver, "cancel": h.cancel, "requestCancel": h.requestCancel, "answerStaleCancel": h.answerStaleCancel,
			"refuseCancel": h.refuseCancel, "revise": h.revise, "movePickup": h.movePickup,
			"advance": h.advance, "advance2": h.advance, "": h.check,
		})
	})
}
