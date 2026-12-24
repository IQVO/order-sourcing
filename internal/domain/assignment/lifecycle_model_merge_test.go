package assignment

import (
	"slices"
	"strconv"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// The promise revision, the merge (ADR 0015) and the vendor-answer (ADR 0023) commands of the
// model-based test, plus the advance step and the invariant check.

func (h *pbtAssignment) reviseExp(rev Revision, best *Candidate) pbtExp {
	prev := h.state
	checked := prev == StateQueued || prev == StateUnsourceable
	switch {
	case h.state == StateDelivered || h.state == StateCancelled:
		return pbtRefuse(shared.ErrIllegalTransition)
	case rev.RevisionNo <= h.revNo:
		return pbtRefuse(ErrStaleRevision)
	case rev.DeliverByEarliest.After(rev.DeliverByLatest):
		return pbtInvalid()
	case checked && best != nil && best.ETA.After(rev.DeliverByLatest):
		return pbtRefuse(ErrCandidateBreaksPromise)
	}
	events := []pbtEv{pbtE("FulfillmentConstraintRevised", strconv.Itoa(rev.RevisionNo))}
	switch {
	case prev == StateUnsourceable && best != nil:
		return pbtTo(StateQueued, events...)
	case prev == StateQueued && best == nil:
		return pbtTo(StateUnsourceable, append(events, pbtUnsourceable(ReasonNoCandidate))...)
	case prev == StateQueued:
		return pbtTo(StateQueued, append(events, h.moveEvents(best.NodeID, ReasonPromiseRevised)...)...)
	}
	return pbtTo(prev, events...)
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
	// the candidate is drawn against the NEW deadline, with no exclusion
	oldDeadline, oldExcluded := h.deadline, h.excluded
	h.deadline, h.excluded = rev.DeliverByLatest, map[string]bool{}
	best := h.drawBest(t, "best", true)
	h.deadline, h.excluded = oldDeadline, oldExcluded
	now := h.tick(t)
	releaseAt := h.now.Add(time.Duration(rapid.IntRange(0, 6).Draw(t, "releaseInH")) * time.Hour)
	prev := h.state
	exp := h.reviseExp(rev, best)
	if h.run(t, "revise", exp, func() ([]shared.Event, error) { return h.a.ApplyRevisedPromise(rev, best, releaseAt, now) }) {
		h.revNo, h.deadline, h.excluded = rev.RevisionNo, rev.DeliverByLatest, map[string]bool{}
		if prev == StateQueued || prev == StateUnsourceable {
			h.setCand(best, releaseAt)
		}
	}
}

func pbtMember(id ID, lines int, latest time.Time) MergedMember {
	ls := make([]Line, lines)
	for i := range ls {
		ls[i] = Line{LineNo: i + 1, CatalogItemID: "cat-9", Quantity: 1}
	}
	return MergedMember{ID: id, OrderID: "ord-" + string(id), GroupNo: 1, PromiseID: "prm-" + string(id), DeliverByLatest: latest, Lines: ls}
}

// pbtFollowers is one drawn set of followers and what the model predicts of it: the ids ascending and
// the earliest promised latest delivery of the whole merge (carrier included).
type pbtFollowers struct {
	members []MergedMember
	ids     []ID
	latest  time.Time
	ok      bool
}

// drawFollowers draws the followers of a merged release, in any order, each with its own promised
// latest delivery around the carrier's; ok is false for every shape the aggregate must refuse (none,
// the carrier itself, a duplicate, a bad id, more than MaxLines lines in the union). "full" makes the
// union exactly MaxLines lines, which is accepted.
func (h *pbtAssignment) drawFollowers(t *rapid.T) pbtFollowers {
	out := pbtFollowers{latest: h.deadline, ok: true}
	ids := []ID{"asg-3", "asg-2"}[:rapid.IntRange(1, 2).Draw(t, "nFollowers")]
	member := func(id ID, lines int) MergedMember {
		latest := h.deadline.Add(time.Duration(rapid.IntRange(-3, 3).Draw(t, "memberLatestH")) * time.Hour)
		if latest.Before(out.latest) {
			out.latest = latest
		}
		return pbtMember(id, lines, latest)
	}
	kind := h.pick(t, "followersKind", "good", "good", "full", "none", "self", "dup", "badId", "tooMany")
	for i, id := range ids {
		lines := 1
		if i == 0 && (kind == "full" || kind == "tooMany") { // carrier lines + this + the others = MaxLines (+1)
			lines = MaxLines - len(releaseLines()) - (len(ids) - 1)
		}
		if i == 0 && kind == "tooMany" {
			lines++
		}
		out.members = append(out.members, member(id, lines))
	}
	switch kind {
	case "none":
		out.members, out.ok = nil, false
	case "self":
		out.members, out.ok = append(out.members, member("asg-1", 1)), false
	case "dup":
		out.members, out.ok = append(out.members, member(ids[0], 1)), false
	case "badId":
		out.members, out.ok = append(out.members, member("bad id!", 1)), false
	case "tooMany":
		out.ok = false
	}
	out.ids = slices.Sorted(slices.Values(ids))
	return out
}

func (h *pbtAssignment) releaseConsolidated(t *rapid.T) {
	best := h.drawBest(t, "best", true)
	f := h.drawFollowers(t)
	lines, fcts, goodInput := h.releaseInput(t)
	now := h.tick(t)
	var exp pbtExp
	switch {
	case best == nil, !h.keyed, !f.ok:
		exp = pbtInvalid()
	case h.movable() != nil:
		exp = pbtRefuse(h.movable())
	case h.candErr(best) != nil:
		exp = pbtRefuse(h.candErr(best))
	case !goodInput:
		exp = pbtInvalid()
	default:
		no, m := len(h.releases)+1, len(f.ids)+1
		exp = pbtTo(StateReleased, append(h.moveEvents(best.NodeID, ReasonReleaseRecheck),
			pbtE("FulfillmentReleasedToNode", pbtRel(no, best.NodeID, m), f.latest.Format(time.RFC3339)), pbtDecided(pbtRel(no, best.NodeID, 0), "", m),
			pbtE("AssignmentsConsolidated", pbtRel(no, best.NodeID, m)))...)
	}
	if h.run(t, "releaseConsolidated", exp, func() ([]shared.Event, error) {
		return h.a.ReleaseConsolidated(best, lines, f.members, fcts, now)
	}) {
		h.opened(best)
		h.members = f.ids
	}
}

func (h *pbtAssignment) releaseAsFollower(t *rapid.T) {
	best := h.drawBest(t, "best", true)
	carrier := ID(h.pick(t, "carrier", "asg-9", "asg-1", "bad id!"))
	count := []int{2, 3, 1}[rapid.IntRange(0, 2).Draw(t, "countIdx")]
	if h.good {
		count = 2
	}
	lines, fcts, goodInput := h.releaseInput(t)
	now := h.tick(t)
	var exp pbtExp
	switch {
	case best == nil, count < 2, carrier != "asg-9", !h.keyed:
		exp = pbtInvalid()
	case h.movable() != nil:
		exp = pbtRefuse(h.movable())
	case h.candErr(best) != nil:
		exp = pbtRefuse(h.candErr(best))
	case !goodInput:
		exp = pbtInvalid()
	default:
		rel := pbtRel(len(h.releases)+1, best.NodeID, 0)
		exp = pbtTo(StateReleased, append(h.moveEvents(best.NodeID, ReasonReleaseRecheck), pbtDecided(rel, string(carrier), count))...)
	}
	if h.run(t, "releaseAsFollower", exp, func() ([]shared.Event, error) {
		return h.a.ReleaseAsFollower(carrier, best, lines, count, fcts, now)
	}) {
		h.opened(best)
		h.carrierOf = carrier
	}
}

func (h *pbtAssignment) lockFollower(t *rapid.T) {
	merged := []ID{"asg-1", "asg-9"}
	now := h.tick(t)
	var exp pbtExp
	switch {
	case h.carrierOf == "":
		exp = pbtRefuse(shared.ErrIllegalTransition)
	case h.committed():
		exp = pbtNoop() // the follower's last release is the accepted one
	case h.pendingNo() == 0:
		exp = pbtRefuse(ErrReleaseNotPending)
	default:
		exp = pbtTo(StateLocked, h.lockedEv(h.cand.node, merged))
	}
	if h.run(t, "lockFollower", exp, func() ([]shared.Event, error) { return h.a.LockFollower(merged, now, now) }) {
		h.locked()
	}
}

func (h *pbtAssignment) requeue(t *rapid.T) {
	best := h.drawBest(t, "best", true)
	releaseAt := h.now.Add(time.Duration(rapid.IntRange(0, 6).Draw(t, "releaseInH")) * time.Hour)
	d := Dissolution{Reason: ReasonPromiseRevised, TriggerID: "asg-2", MemberIDs: []ID{"asg-1", "asg-2"}}
	now := h.tick(t)
	no := len(h.releases)
	var exp pbtExp
	switch {
	case h.state != StateReleased || !h.merged():
		exp = pbtRefuse(shared.ErrIllegalTransition)
	case best != nil && h.candErr(best) != nil:
		exp = pbtRefuse(h.candErr(best))
	default:
		var events []pbtEv
		if len(h.members) > 0 {
			events = append(events, pbtE("FulfillmentReleaseWithdrawn", strconv.Itoa(no), d.Reason))
		}
		to := StateUnsourceable
		if best == nil {
			events = append(events, pbtUnsourceable(ReasonNoCandidate))
		} else {
			to, events = StateQueued, append(events, h.moveEvents(best.NodeID, ReasonConsolidationWithdrawn)...)
		}
		exp = pbtTo(to, append(events, h.deconsolidation(no, d.Reason, d.TriggerID, d.MemberIDs)...)...)
	}
	if h.run(t, "requeue", exp, func() ([]shared.Event, error) { return h.a.Requeue(best, releaseAt, d, now) }) {
		h.releases[no-1] = OutcomeWithdrawn
		h.carrierOf, h.members = "", nil
		h.setCand(best, releaseAt)
	}
}

// answerable is the model of a vendor answer that applies: a pending cancel request on the pending release no.
func (h *pbtAssignment) answerable(no int) bool { return h.cancelReq == 1 && h.pendingNo() == no }

func (h *pbtAssignment) grantRequestedCancel(t *rapid.T) {
	no := h.releaseNo(t)
	now := h.tick(t)
	exp := pbtNoop()
	if h.answerable(no) {
		exp = pbtTo(StateCancelled, pbtCancelled(h.reqReason))
	}
	if h.run(t, "grantRequestedCancel", exp, func() ([]shared.Event, error) { return h.a.GrantRequestedCancel(no, now), nil }) {
		h.cancelReq, h.cand, h.releaseAt = 2, nil, time.Time{}
	}
}

func (h *pbtAssignment) denyRequestedCancel(t *rapid.T) {
	no := h.releaseNo(t)
	now := h.tick(t)
	exp := pbtNoop()
	if h.answerable(no) {
		exp = pbtTo(StateLocked, h.lockedEv(h.cand.node, nil), pbtCancelRefused(ReasonCancelAfterAcknowledgement))
	}
	if h.run(t, "denyRequestedCancel", exp, func() ([]shared.Event, error) { return h.a.DenyRequestedCancel(no, now), nil }) {
		h.locked()
	}
}

// advance performs the next happy-path step for the current state with valid payloads, so runs reach
// the deep states (LOCKED, SHIPPED, DELIVERED, a merged lock) that random commands rarely get to.
func (h *pbtAssignment) advance(t *rapid.T) {
	var step func(*rapid.T)
	switch h.state {
	case StateQueued:
		steps := []func(*rapid.T){h.release, h.release, h.reoptimise, h.revise}
		if h.keyed {
			steps = []func(*rapid.T){h.release, h.releaseConsolidated, h.releaseAsFollower, h.reoptimise, h.revise}
		}
		step = rapid.SampledFrom(steps).Draw(t, "queuedStep")
	case StateReleased:
		step = h.advanceReleased(t)
	case StateLocked:
		step = rapid.SampledFrom([]func(*rapid.T){h.ship, h.ship, h.movePickup}).Draw(t, "lockedStep")
	case StateShipped:
		step = h.deliver
	case StateUnsourceable:
		step = h.revise
	default:
		return
	}
	h.good = true
	defer func() { h.good = false }()
	step(t)
}

// advanceReleased picks the vendor's (or the merge's) next answer to a RELEASED assignment; a merged
// member also gets the cancel commands it must refuse (ErrCancelWhileMerged).
func (h *pbtAssignment) advanceReleased(t *rapid.T) func(*rapid.T) {
	steps := []func(*rapid.T){h.lock, h.refuse, h.requestCancel, h.requestCancel}
	switch {
	case h.carrierOf != "":
		steps = []func(*rapid.T){h.lockFollower, h.lockFollower, h.requeue, h.requestCancel, h.cancel}
	case len(h.members) > 0:
		steps = []func(*rapid.T){h.lock, h.lock, h.requeue, h.refuse, h.refuse, h.requestCancel, h.cancel}
	case h.cancelReq == 1:
		steps = []func(*rapid.T){h.lock, h.refuse, h.grantRequestedCancel, h.grantRequestedCancel, h.denyRequestedCancel, h.denyRequestedCancel, h.answerStaleCancel, h.answerStaleCancel}
	}
	return rapid.SampledFrom(steps).Draw(t, "releasedStep")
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
	h.checkLinks(t, s)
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
	if h.committed() && (s.Candidate.NodeID != h.lockedNode || s.PickupDepartureID != h.pickup) {
		t.Fatalf("after LOCKED: candidate %s pickup %s, model locked on %s pickup %s", s.Candidate.NodeID, s.PickupDepartureID, h.lockedNode, h.pickup)
	}
}

func (h *pbtAssignment) checkReleases(t *rapid.T, s Snapshot) {
	if len(s.Releases) != len(h.releases) {
		t.Fatalf("%d releases, model %d", len(s.Releases), len(h.releases))
	}
	pending := 0
	for i, r := range s.Releases {
		if r.No != i+1 || r.Outcome != h.releases[i] || r.NodeID != h.relNodes[i] {
			t.Fatalf("release %d = %+v, model outcome %s node %s", i+1, r, h.releases[i], h.relNodes[i])
		}
		if r.Outcome == OutcomePending {
			pending++
		}
	}
	if pending > 1 {
		t.Fatalf("%d releases are PENDING: at most one", pending)
	}
	if !slices.Equal(s.TrackingNumbers, h.tracking) || len(s.Delivered) != len(h.delivered) {
		t.Fatalf("tracking %v delivered %v, model %v %v", s.TrackingNumbers, s.Delivered, h.tracking, h.delivered)
	}
}

func (h *pbtAssignment) checkLinks(t *rapid.T, s Snapshot) {
	if s.ConsolidatedInto != h.carrierOf || !slices.Equal(s.Members, h.members) {
		t.Fatalf("merge links into=%q members=%v, model %q %v", s.ConsolidatedInto, s.Members, h.carrierOf, h.members)
	}
	r := s.CancelRequest
	switch h.cancelReq {
	case 0:
		if r != (CancelRequest{}) {
			t.Fatalf("cancel request = %+v, model none", r)
		}
	default:
		if r.Answered != (h.cancelReq == 2) || !r.RequestedAt.Equal(h.reqAt) || r.Reason != h.reqReason {
			t.Fatalf("cancel request = %+v, model %d at %s %q", r, h.cancelReq, h.reqAt, h.reqReason)
		}
	}
}
