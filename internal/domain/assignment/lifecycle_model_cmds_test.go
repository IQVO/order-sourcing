package assignment

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// The single-group commands of the model-based test (see lifecycle_model_prop_test.go).

func pbtSameRelease(old, next, now time.Time) bool {
	return old.Equal(next) || (!old.After(now) && !next.After(now))
}

// moveEvents is what a new candidate raises: FulfillmentReassigned when the node changed, nothing otherwise.
func (h *pbtAssignment) moveEvents(to, why string) []pbtEv {
	if h.cand == nil || h.cand.node == to {
		return nil
	}
	return []pbtEv{pbtReassigned(h.cand.node, to, why)}
}

func (h *pbtAssignment) lockedEv(node string, merged []ID) pbtEv {
	return pbtLocked(node+"/"+string(h.carrierOf), merged)
}

func (h *pbtAssignment) setCand(best *Candidate, releaseAt time.Time) {
	h.cand, h.releaseAt = nil, time.Time{}
	if best != nil {
		h.cand, h.releaseAt = &pbtCand{node: best.NodeID, cost: best.Cost}, releaseAt
	}
}

func (h *pbtAssignment) reoptimise(t *rapid.T) {
	best := h.drawBest(t, "best", true)
	ver := []int64{0, h.version, h.version + 1}[rapid.IntRange(0, 2).Draw(t, "ver")]
	if h.good {
		ver = h.version
	}
	releaseAt := h.now.Add(time.Duration(rapid.IntRange(-3, 6).Draw(t, "releaseInH")) * time.Hour)
	now := h.tick(t)
	var exp pbtExp
	switch {
	case h.movable() != nil:
		exp = pbtRefuse(h.movable())
	case ver != 0 && ver != h.version:
		exp = pbtRefuse(ErrStaleAssignmentVersion)
	case best == nil:
		exp = pbtTo(StateUnsourceable, pbtUnsourceable(ReasonNoCandidate))
	case h.candErr(best) != nil:
		exp = pbtRefuse(h.candErr(best))
	case h.cand.node == best.NodeID && h.cand.cost == best.Cost && pbtSameRelease(h.releaseAt, releaseAt, now):
		exp = pbtNoop()
	default:
		// a move to another node raises FulfillmentReassigned; a new cost or release point on the
		// same node is saved (version bump) without an event (see Observations in PBT.md)
		exp = pbtTo(StateQueued, h.moveEvents(best.NodeID, ReasonReoptimised)...)
	}
	if h.run(t, "reoptimise", exp, func() ([]shared.Event, error) { return h.a.Reoptimise(best, releaseAt, ver, now) }) {
		h.setCand(best, releaseAt)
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

// opened records a new PENDING release to node.
func (h *pbtAssignment) opened(best *Candidate) {
	h.cand, h.releaseAt = &pbtCand{node: best.NodeID, cost: best.Cost}, time.Time{}
	h.releases = append(h.releases, OutcomePending)
	h.relNodes = append(h.relNodes, best.NodeID)
}

// releaseEvents is what a single-group release raises: the reassignment when the node changed, the
// release to the node and its analytics fact.
func (h *pbtAssignment) releaseEvents(best *Candidate) []pbtEv {
	rel := pbtRel(len(h.releases)+1, best.NodeID, 0)
	return append(h.moveEvents(best.NodeID, ReasonReleaseRecheck), pbtE("FulfillmentReleasedToNode", rel, h.deadline.Format(time.RFC3339)),
		pbtDecided(rel, "", 0))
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
		exp = pbtTo(StateUnsourceable, pbtUnsourceable(ReasonNoCandidate))
	case h.candErr(best) != nil:
		exp = pbtRefuse(h.candErr(best))
	case !goodInput:
		exp = pbtInvalid()
	default:
		exp = pbtTo(StateReleased, h.releaseEvents(best)...)
	}
	if h.run(t, "release", exp, func() ([]shared.Event, error) { return h.a.Release(best, lines, fcts, now) }) {
		if best == nil {
			h.setCand(nil, time.Time{})
			return
		}
		h.opened(best)
	}
}

// deconsolidation is the AssignmentsDeconsolidated a carrier raises when its merge ends (nil unless a carrier).
func (h *pbtAssignment) deconsolidation(no int, reason string, trigger ID, members []ID) []pbtEv {
	if len(h.members) == 0 {
		return nil
	}
	return []pbtEv{pbtE("AssignmentsDeconsolidated", strconv.Itoa(no), reason, string(trigger), pbtIDs(members))}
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
		return pbtTo(StateCancelled, pbtCancelled(h.reqReason))
	}
	why := ReasonPurchaseOrderExpired
	if outcome == OutcomeRejected {
		why = ReasonPurchaseOrderRejected
	}
	end := h.deconsolidation(no, why, "", h.mergedIDs())
	if best == nil {
		return pbtTo(StateUnsourceable, append([]pbtEv{pbtUnsourceable(ReasonNodeRefused)}, end...)...)
	}
	// the refused node is excluded BEFORE the candidate is checked: a refusal that fails here rolls back whole
	switch {
	case h.excluded[best.NodeID] || best.NodeID == h.cand.node:
		return pbtRefuse(ErrNodeExcluded)
	case best.ETA.After(h.deadline):
		return pbtRefuse(ErrCandidateBreaksPromise)
	}
	return pbtTo(StateQueued, append([]pbtEv{pbtReassigned(h.cand.node, best.NodeID, why)}, end...)...)
}

func (h *pbtAssignment) refuse(t *rapid.T) {
	outcome := Outcome(h.pick(t, "outcome", string(OutcomeRejected), string(OutcomeExpired), string(OutcomeAccepted), "BOGUS"))
	reason := h.pick(t, "reasonCode", "OUT_OF_STOCK", "", " padded ", "bad\x01")
	no := h.releaseNo(t)
	best := h.drawBest(t, "best", true)
	if h.good && best != nil && best.NodeID == h.cand.node {
		best = h.nextFree(best)
	}
	releaseAt := h.now.Add(time.Duration(rapid.IntRange(0, 6).Draw(t, "releaseInH")) * time.Hour)
	now := h.tick(t)
	refused := h.cand // the pending release is to the candidate node
	exp := h.refuseExp(outcome, reason, no, best)
	if !h.run(t, "refuse", exp, func() ([]shared.Event, error) {
		return h.a.RefuseRelease(no, outcome, reason, best, releaseAt, now)
	}) {
		return
	}
	h.releases[len(h.releases)-1] = outcome
	if exp.to == StateCancelled { // a refusal that answers a pending cancel request cancels instead of excluding
		h.cancelReq, h.cand, h.releaseAt = 2, nil, time.Time{}
		return
	}
	h.excluded[refused.node] = true
	h.carrierOf, h.members = "", nil
	h.setCand(nil, time.Time{})
	if exp.to == StateQueued {
		h.setCand(best, releaseAt)
	}
}

func (h *pbtAssignment) lockExp(no int) pbtExp {
	switch {
	case h.committed() && len(h.releases) > 0 && no == len(h.releases) && h.releases[no-1] == OutcomeAccepted:
		return pbtNoop()
	case h.committed():
		return pbtRefuse(ErrAssignmentLocked)
	case h.state == StateCancelled:
		return pbtRefuse(shared.ErrIllegalTransition)
	case h.carrierOf != "": // a follower locks with its carrier only
		return pbtRefuse(ErrReleaseNotPending)
	case h.pendingNo() == 0 || h.pendingNo() != no:
		return pbtRefuse(ErrReleaseNotPending)
	}
	events := []pbtEv{h.lockedEv(h.cand.node, h.sortedMerged())}
	if h.cancelReq == 1 {
		events = append(events, pbtCancelRefused(ReasonCancelAfterAcknowledgement))
	}
	return pbtTo(StateLocked, events...)
}

// locked records the acceptance of the pending release.
func (h *pbtAssignment) locked() {
	h.releases[len(h.releases)-1] = OutcomeAccepted
	h.lockedNode, h.pickup = h.cand.node, "dep-"+h.cand.node
	if h.cancelReq == 1 {
		h.cancelReq = 2
	}
}

func (h *pbtAssignment) lock(t *rapid.T) {
	no := h.releaseNo(t)
	now := h.tick(t)
	if h.run(t, "lock", h.lockExp(no), func() ([]shared.Event, error) { return h.a.Lock(no, now, now) }) {
		h.locked()
	}
}

func (h *pbtAssignment) ship(t *rapid.T) {
	n := rapid.IntRange(1, 3).Draw(t, "packages")
	nos := make([]string, n)
	for i := range nos {
		nos[i] = "trk-" + strconv.Itoa(len(h.tracking)+i+1)
	}
	// A repeated number is refused: the group could never be fully delivered (each number is
	// remembered once, ADR 0002 A8).
	switch h.pick(t, "trackingKind", "good", "good", "none", "blank", "repeat") {
	case "none":
		nos = nil
	case "blank":
		nos[0] = " "
	case "repeat":
		nos = []string{nos[0], nos[0]}
	}
	valid := len(nos) >= 1 && !slices.Contains(nos, " ") && len(slices.Compact(slices.Clone(nos))) == len(nos)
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
		exp = pbtTo(StateShipped, pbtE("FulfillmentShipped", h.lockedNode, strings.Join(nos, ",")))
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
		exp = pbtTo(StateShipped) // progress only: saved, no event
	default:
		exp = pbtTo(StateDelivered, pbtE("FulfillmentDelivered"))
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
	case h.state == StateReleased && h.merged():
		exp = pbtRefuse(ErrCancelWhileMerged)
	case !shared.ValidTextN(reason, MaxReason):
		exp = pbtInvalid()
	default:
		exp = pbtTo(StateCancelled, pbtCancelled(reason))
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
	case h.merged():
		exp = pbtRefuse(ErrCancelWhileMerged)
	case h.cancelReq == 1:
		exp = pbtNoop()
	case !shared.ValidTextN(reason, MaxReason):
		exp = pbtInvalid()
	default:
		exp = pbtTo(StateReleased, pbtE("FulfillmentCancelRequested", strconv.Itoa(len(h.releases)), reason))
	}
	if h.run(t, "requestCancel", exp, func() ([]shared.Event, error) { return h.a.RequestCancel(reason, now) }) {
		h.cancelReq, h.reqAt, h.reqReason = 1, now, reason
	}
}

func (h *pbtAssignment) answerStaleCancel(t *rapid.T) {
	before := h.now.Add(time.Duration(rapid.IntRange(-2, 2).Draw(t, "beforeH")) * time.Hour)
	if h.good {
		before = h.now // the request was made at or before the last instant the model saw
	}
	now := h.tick(t)
	exp := pbtNoop()
	if h.cancelReq == 1 && !h.reqAt.After(before) {
		exp = pbtTo(StateCancelled, pbtCancelled(h.reqReason))
	}
	if h.run(t, "answerStaleCancel", exp, func() ([]shared.Event, error) { return h.a.AnswerStaleCancel(before, now) }) {
		h.cancelReq, h.cand, h.releaseAt = 2, nil, time.Time{}
	}
}

func (h *pbtAssignment) refuseCancel(t *rapid.T) {
	now := h.tick(t)
	exp := pbtRefuse(shared.ErrIllegalTransition)
	switch {
	case h.committed():
		exp = pbtTo(h.state, pbtCancelRefused(ReasonCancelAfterLock))
	case h.state == StateReleased && h.merged():
		exp = pbtTo(h.state, pbtCancelRefused(ReasonCancelWhileMerged))
	}
	h.run(t, "refuseCancel", exp, func() ([]shared.Event, error) { return h.a.RefuseCancel(now) })
}

func (h *pbtAssignment) movePickup(t *rapid.T) {
	to := h.pick(t, "to", "dep-n2", "dep-n1", "dep-n3", "bad id!")
	from := h.pick(t, "from", "", "dep-n1", "dep-n2", "bad id!")
	if h.good {
		from = ""
		if to == h.pickup {
			to = "dep-moved"
		}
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
		exp = pbtTo(StateLocked) // saved, no event
	}
	if h.run(t, "movePickup", exp, func() ([]shared.Event, error) { return nil, h.a.MovePickup(from, to, now) }) {
		h.pickup = to
	}
}
