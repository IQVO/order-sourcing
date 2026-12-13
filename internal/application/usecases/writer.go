// Package usecases holds the application's use cases: one per command of the
// FulfillmentAssignment, one per REST operation, the read-model projections and
// the queue sweep. Every command follows one shape inside ONE ports.UnitOfWork:
// claim the inbox row (Kafka triggers), load the aggregate, call the domain,
// save it and append the raised events to the outbox. Domain, shared and port
// errors pass through unchanged (errors.Is keeps working): the adapters map
// them to problem types or to a consumer action.
package usecases

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/claudioed/order-sourcing/internal/application/ports"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// Deps bundles the ports the use cases need.
type Deps struct {
	Assignments ports.AssignmentRepository
	ReadModels  ports.ReadModels
	World       ports.WorldReader
	Outbox      ports.EventOutbox
	Inbox       ports.Inbox
	UoW         ports.UnitOfWork
	Clock       ports.Clock
	IDs         ports.IDGenerator
	// Metrics records the business outcome of each queued shipment group; nil
	// records nothing, so unit tests need no wiring.
	Metrics ports.SourcingMetrics
	// Policies is the SourcingPolicy repository (ADR 0014); nil means the
	// default policy always applies and nothing can be published, so unit tests
	// need no wiring. PolicyMetrics records what the policy did; nil records
	// nothing.
	Policies      ports.PolicyRepository
	PolicyMetrics ports.PolicyMetrics
	// ConsolidationMetrics records merges, withdrawals, refused cancels and stale
	// acceptances (ADR 0015); nil records nothing.
	ConsolidationMetrics ports.ConsolidationMetrics
	// CancelAnswerMetrics counts vendor cancel answers that contradict the
	// group's state (ADR 0024); nil records nothing.
	CancelAnswerMetrics ports.CancelAnswerMetrics
	// CancelHandshake (VENDOR_CANCEL_HANDSHAKE) passes the cancel of a RELEASED
	// group on to the vendor instead of cancelling at once (ADR 0023; cmd/api
	// defaults it to true, ADR 0024); false keeps the immediate cancel. CancelAnswerTTL (VENDOR_CANCEL_ANSWER_TTL) is
	// how long a request waits for its answer before the sweep grants it; zero
	// means DefaultCancelAnswerTTL.
	CancelHandshake bool
	CancelAnswerTTL time.Duration
}

// Meta identifies the Kafka message that triggered a command. A zero Meta (a
// REST or scheduler trigger) skips the inbox.
type Meta struct {
	EventID   string
	EventType string
}

// metrics returns the configured SourcingMetrics or a no-op.
func (d Deps) metrics() ports.SourcingMetrics {
	if d.Metrics != nil {
		return d.Metrics
	}
	return noMetrics{}
}

// noMetrics is the SourcingMetrics of a Deps without one.
type noMetrics struct{}

func (noMetrics) GroupSourced(context.Context, string)   {}
func (noMetrics) SourcingFailed(context.Context, string) {}

// policyMetrics returns the configured PolicyMetrics or a no-op.
func (d Deps) policyMetrics() ports.PolicyMetrics {
	if d.PolicyMetrics != nil {
		return d.PolicyMetrics
	}
	return noPolicyMetrics{}
}

// noPolicyMetrics is the PolicyMetrics of a Deps without one.
type noPolicyMetrics struct{}

func (noPolicyMetrics) PolicyVersionRead(context.Context, int)  {}
func (noPolicyMetrics) BudgetPreferred(context.Context, string) {}

// consolidationMetrics returns the configured ConsolidationMetrics or a no-op.
func (d Deps) consolidationMetrics() ports.ConsolidationMetrics {
	if d.ConsolidationMetrics != nil {
		return d.ConsolidationMetrics
	}
	return noConsolidationMetrics{}
}

// noConsolidationMetrics is the ConsolidationMetrics of a Deps without one.
type noConsolidationMetrics struct{}

func (noConsolidationMetrics) Consolidated(context.Context, int) {}
func (noConsolidationMetrics) Withdrawn(context.Context, string) {}
func (noConsolidationMetrics) CancelRefused(context.Context)     {}
func (noConsolidationMetrics) StaleAccept(context.Context)       {}

// cancelAnswerMetrics returns the configured CancelAnswerMetrics or a no-op.
func (d Deps) cancelAnswerMetrics() ports.CancelAnswerMetrics {
	if d.CancelAnswerMetrics != nil {
		return d.CancelAnswerMetrics
	}
	return noCancelAnswerMetrics{}
}

// noCancelAnswerMetrics is the CancelAnswerMetrics of a Deps without one.
type noCancelAnswerMetrics struct{}

func (noCancelAnswerMetrics) ContradictingCancelAnswer(context.Context, string) {}

// writer is what every command embeds.
type writer struct{ Deps }

// now returns the clock's current time in UTC.
func (w writer) now() time.Time { return w.Clock.Now().UTC() }

// publish appends the raised events to the outbox, on the ctx of the unit of work.
func (w writer) publish(ctx context.Context, events []shared.Event) error {
	if err := w.Outbox.Append(ctx, events...); err != nil {
		return fmt.Errorf("append events to outbox: %w", err)
	}
	return nil
}

// claim records the CloudEvents id in the inbox; it reports true when this
// message was already processed and the effect must be skipped.
func (w writer) claim(ctx context.Context, m Meta) (bool, error) {
	if m.EventID == "" {
		return false, nil
	}
	first, err := w.Inbox.Claim(ctx, m.EventID, m.EventType)
	if err != nil {
		return false, fmt.Errorf("claim inbox row: %w", err)
	}
	return !first, nil
}

// persist saves the aggregate and publishes its events when the version moved
// since the load (a no-op command changes nothing and writes nothing).
func (w writer) persist(ctx context.Context, a *assignment.Assignment, before int64, events []shared.Event) error {
	if a.Version() == before {
		return nil
	}
	if err := w.Assignments.Save(ctx, a); err != nil {
		return err
	}
	return w.publish(ctx, events)
}

// transact runs attempt in a unit of work. A ports.ErrConcurrentUpdate means
// another writer got in between the load and the save, so the whole attempt
// runs once more on fresh state before the conflict is reported.
func transact[T any](ctx context.Context, uow ports.UnitOfWork, attempt func(ctx context.Context) (T, error)) (T, error) {
	var out T
	run := func(ctx context.Context) error {
		v, err := attempt(ctx)
		if err != nil {
			return err
		}
		out = v
		return nil
	}
	err := uow.Do(ctx, run)
	if errors.Is(err, ports.ErrConcurrentUpdate) {
		err = uow.Do(ctx, run)
	}
	if err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}

// found reports whether a lookup hit: a nil error is a hit, ports.ErrNotFound
// a miss, anything else a failure.
func found(err error) (bool, error) {
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ports.ErrNotFound):
		return false, nil
	default:
		return false, err
	}
}
