package usecases

import (
	"context"
	"fmt"
	"time"

	"github.com/claudioed/order-sourcing/internal/domain/assignment"
	"github.com/claudioed/order-sourcing/internal/domain/network"
)

// DefaultCancelHandshake is whether the cancel of a RELEASED vendor group is
// passed on to the vendor when VENDOR_CANCEL_HANDSHAKE is unset: on since
// vendor-connectivity answers the request (ADR 0024). cmd/api and the
// acceptance scenarios of the default configuration both read it.
const DefaultCancelHandshake = true

// DefaultCancelAnswerTTL is how long a cancel request passed on to the vendor
// waits for its answer before the sweep grants it (ADR 0023).
const DefaultCancelAnswerTTL = 15 * time.Minute

// cancelAnswerTTL returns the configured answer timeout or the default.
func (d Deps) cancelAnswerTTL() time.Duration {
	if d.CancelAnswerTTL > 0 {
		return d.CancelAnswerTTL
	}
	return DefaultCancelAnswerTTL
}

// handshake reports whether the cancel of a is passed on to the vendor
// (ADR 0023): the handshake is on, a is RELEASED and not merged, and the node
// of its pending release is a vendor node, whose purchase order
// vendor-connectivity holds. Anything else cancels (or refuses) at once, and
// so does a node missing from the read model.
func (w writer) handshake(ctx context.Context, a *assignment.Assignment) (bool, error) {
	if !w.CancelHandshake || a.State() != assignment.StateReleased || a.Merged() {
		return false, nil
	}
	n, err := w.ReadModels.GetNode(ctx, a.CurrentNodeID())
	if ok, err := found(err); err != nil || !ok {
		return false, err
	}
	return n.Operator == network.OperatorVendor, nil
}

// answerStaleCancels grants up to limit cancel requests older than the answer
// timeout (ADR 0023), each in its own unit of work.
func (s *SweepQueue) answerStaleCancels(ctx context.Context, res *SweepResult, errs *[]error, limit int) error {
	before := s.w.now().Add(-s.w.cancelAnswerTTL())
	due, err := s.repo.CancelRequestsDue(ctx, before, limit)
	if err != nil {
		return fmt.Errorf("list stale cancel requests: %w", err)
	}
	for _, id := range due {
		s.count(res, &res.CancelsAnswered, errs, id, func() error { return s.answerStaleCancel(ctx, id, before) })
	}
	return nil
}

// answerStaleCancel grants the cancel request of one assignment when it is
// still pending and was made at or before requestedBefore.
func (s *SweepQueue) answerStaleCancel(ctx context.Context, id assignment.ID, requestedBefore time.Time) error {
	_, err := transact(ctx, s.w.UoW, func(ctx context.Context) (struct{}, error) {
		a, err := s.w.Assignments.Get(ctx, id)
		if err != nil {
			return struct{}{}, err
		}
		v := a.Version()
		events, err := a.AnswerStaleCancel(requestedBefore, s.w.now())
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, s.w.persist(ctx, a, v, events)
	})
	return err
}
