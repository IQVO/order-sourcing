// Package kafka holds this service's INBOUND Kafka consumers (ADR 0003): the
// demand copy (order-management's SiteSkuDemandChanged), the product copy
// (product-master's ProductClassified / ProductDimensionsDeclared /
// ProductMeasured) and the layout copy (facility-layout's ZoneRegistered /
// LocationSlotRegistered / LocationSlotDecommissioned). Every consumer decodes
// CloudEvents 1.0 only, via internal/adapters/kafka/cloudevents, and
// dispatches on the FULL `type` string.
//
// Delivery guarantee: AT-LEAST-ONCE with an ATOMIC effect. Each message is
// handled inside ONE ports.UnitOfWork (processed-event claim + upsert commit
// or roll back together, see the usecases.Apply* consumer use cases) and its
// offset is committed only AFTER handling returned nil (FetchMessage +
// CommitMessages). Handling returns a non-nil error ONLY for transient
// failures; the run loop then retries the SAME message with capped
// exponential backoff, and after a bounded number of attempts dead-letters it
// to "<topic>.dlq" so a stuck message cannot wedge the partition forever.
// Deterministic problems (not a CloudEvent, unknown type, malformed payload,
// invalid values) are logged at WARN and committed past.
package kafka

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"syscall"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

// Reader is the subset of *kafkago.Reader a consumer needs, so unit tests
// never need a live broker. FetchMessage/CommitMessages (not ReadMessage)
// because ReadMessage with a GroupID auto-commits the offset the moment it
// returns, i.e. before the message has been handled -- a failed handling
// would then never be redelivered. Offsets are committed explicitly, after
// success only.
type Reader interface {
	FetchMessage(ctx context.Context) (kafkago.Message, error)
	CommitMessages(ctx context.Context, msgs ...kafkago.Message) error
	Close() error
}

// readerConfig builds a kafka-go reader configuration shared by both
// consumers. GroupID always comes from the caller (an env var at the
// composition root -- never a literal here), satisfying
// internal/architecture/fitness_test.go's
// TestKafkaConsumerGroupNeverHardcodedInline.
//
// CommitInterval is deliberately left UNSET: with a GroupID kafka-go then
// commits synchronously inside CommitMessages, which the run loop calls
// only after a message was handled successfully. Setting it would
// batch/async the commit and reintroduce a window where an offset moves
// without the work being durable.
//
// kafkago.NewReader does not block on the broker, but the consumer-group
// join starts INSIDE it (not at the first FetchMessage). A reader built
// before its topic exists therefore joins against nothing and never
// recovers, so consumers build it lazily, from this config, after the
// topic wait (ADR 0025, topic_wait.go).
func readerConfig(brokers []string, topic, groupID string) kafkago.ReaderConfig {
	return kafkago.ReaderConfig{
		Brokers: brokers,
		Topic:   topic,
		GroupID: groupID,
	}
}

// groupReaderConfig is readerConfig for one group member subscribed to
// several topics (the analytics projector's own two topics, ADR 0013): the
// same explicit-commit semantics, GroupTopics instead of Topic.
func groupReaderConfig(brokers, topics []string, groupID string) kafkago.ReaderConfig {
	return kafkago.ReaderConfig{
		Brokers:     brokers,
		GroupTopics: topics,
		GroupID:     groupID,
	}
}

func defaultLogger(logger *slog.Logger) *slog.Logger {
	if logger == nil {
		return slog.Default()
	}
	return logger
}

// RetryPolicy is the capped exponential backoff the run loop applies while
// the SAME message keeps failing with a transient error. Zero fields fall
// back to DefaultRetryInitial / DefaultRetryMax.
type RetryPolicy struct {
	Initial time.Duration
	Max     time.Duration
}

// Default backoff: 200ms, 400ms, 800ms ... capped at 5s.
const (
	DefaultRetryInitial = 200 * time.Millisecond
	DefaultRetryMax     = 5 * time.Second
)

func (p RetryPolicy) withDefaults() RetryPolicy {
	if p.Initial <= 0 {
		p.Initial = DefaultRetryInitial
	}
	if p.Max <= 0 {
		p.Max = DefaultRetryMax
	}
	return p
}

// next doubles d, capped at p.Max.
func (p RetryPolicy) next(d time.Duration) time.Duration {
	d *= 2
	if d > p.Max {
		return p.Max
	}
	return d
}

// sleepFunc waits d or until ctx is done (returning ctx.Err()). A field so
// tests can record the backoff sequence without really sleeping.
type sleepFunc func(ctx context.Context, d time.Duration) error

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// consumeLoop is the at-least-once run loop shared by both consumers.
type consumeLoop struct {
	reader Reader
	// handle applies one message; non-nil means transient failure => retry.
	handle func(ctx context.Context, msg kafkago.Message) error
	logger *slog.Logger
	name   string
	retry  RetryPolicy
	sleep  sleepFunc

	// maxAttempts and deadLetter bound the handling retry: once handle
	// has failed maxAttempts times for the SAME message, deadLetter is
	// called instead of retrying handle again (see deadletter.go). The
	// zero value (maxAttempts<=0 or deadLetter nil) preserves this
	// loop's original behaviour: retry handle forever, exactly as
	// AnalyticsConsumer still does today.
	maxAttempts int
	deadLetter  func(ctx context.Context, msg kafkago.Message, cause error) error
}

// maxTransientFetchFailures bounds the fetch resilience below: a stalled or
// lost broker connection is retried with the same capped backoff as a failed
// handling, but a broker still unreachable after this many consecutive
// attempts fails the worker (the process exits non-zero, exactly as before,
// so a genuinely dead broker is never silently retried forever).
const maxTransientFetchFailures = 10

// transientFetchError reports whether err is a lost or stalled broker
// connection the reader itself recovers from by redialing on the next
// FetchMessage: an idle TCP read that hit its deadline (long-lived consumer
// connections hit these under conntrack or sidecar idle drops -- observed on
// the local kind cluster, where every consumer's idle connection eventually
// times out), a reset, a half-closed or a cleanly closed connection.
// Everything else -- connection refused, protocol or group errors, a
// canceled caller context -- stays fatal exactly as before.
func transientFetchError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// run fetches one message at a time and does not fetch the next until the
// current one was handled successfully AND its offset committed. It returns
// only when ctx is cancelled, FetchMessage fails non-transiently, or a
// transient broker-connection failure persists past
// maxTransientFetchFailures consecutive attempts (a blip is slept off with
// capped exponential backoff and fetched again; a successful fetch resets
// the counter).
func (l *consumeLoop) run(ctx context.Context) error {
	policy := l.retry.withDefaults()
	sleep := l.sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	delay := policy.Initial
	fetchFailures := 0
	for {
		msg, err := l.reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			if fetchFailures < maxTransientFetchFailures && transientFetchError(err) {
				fetchFailures++
				l.logger.WarnContext(ctx, l.name+" broker connection stalled or lost; fetching again after the backoff",
					"error", sanitizeErr(err), "attempt", fetchFailures, "backoff", delay.String())
				if sleepErr := sleep(ctx, delay); sleepErr != nil {
					return ctx.Err()
				}
				delay = policy.next(delay)
				continue
			}
			return err
		}
		fetchFailures, delay = 0, policy.Initial
		if err := l.handleWithDeadLetter(ctx, policy, sleep, msg); err != nil {
			return err
		}
		// Commit ONLY now. A commit that fails is retried too: the work is
		// already durable, and if the process dies first the redelivery is
		// skipped by the processed-event claim.
		if err := l.retryUntilOK(ctx, policy, sleep, "offset commit", msg, func() error {
			return l.reader.CommitMessages(ctx, msg)
		}); err != nil {
			return err
		}
	}
}

// handleWithDeadLetter retries l.handle on msg with capped backoff,
// exactly like retryUntilOK, UNLESS l.maxAttempts/l.deadLetter are set:
// then, once l.maxAttempts handling attempts have all failed, it
// publishes msg to the dead letter sink instead of retrying handle
// again. The dead-letter PUBLISH itself is retried forever (via
// retryUntilOK) -- a message that could not even be dead-lettered must
// never be silently dropped by committing past it anyway.
func (l *consumeLoop) handleWithDeadLetter(ctx context.Context, p RetryPolicy, sleep sleepFunc, msg kafkago.Message) error {
	if l.maxAttempts <= 0 || l.deadLetter == nil {
		return l.retryUntilOK(ctx, p, sleep, "handling", msg, func() error { return l.handle(ctx, msg) })
	}

	delay := p.Initial
	for attempt := 1; attempt <= l.maxAttempts; attempt++ {
		err := l.handle(ctx, msg)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Shadowed for the rest of this attempt: the log lines and the dead
		// letter join the failed consume span.
		ctx := spanContextOf(ctx, err)
		if errors.Is(err, errPoison) {
			l.logger.ErrorContext(ctx, l.name+" message can never be applied; dead-lettering it without retry",
				"error", sanitizeErr(err), "partition", msg.Partition, "offset", msg.Offset)
			return l.retryUntilOK(ctx, p, sleep, "dead-letter publish", msg, func() error {
				return l.deadLetter(ctx, msg, err)
			})
		}
		if attempt == l.maxAttempts {
			l.logger.ErrorContext(ctx, l.name+" handling failed after the maximum attempts; dead-lettering the message",
				"error", sanitizeErr(err), "partition", msg.Partition, "offset", msg.Offset, "attempts", attempt)
			return l.retryUntilOK(ctx, p, sleep, "dead-letter publish", msg, func() error {
				return l.deadLetter(ctx, msg, err)
			})
		}
		l.logger.ErrorContext(ctx, l.name+" handling failed; retrying the same message",
			"error", sanitizeErr(err), "partition", msg.Partition, "offset", msg.Offset,
			"attempt", attempt, "max_attempts", l.maxAttempts, "retry_in", delay)
		if serr := sleep(ctx, delay); serr != nil {
			return serr
		}
		delay = p.next(delay)
	}
	return nil // unreachable: the loop above always returns
}

// retryUntilOK runs op until it returns nil, sleeping with capped
// exponential backoff between attempts. It gives up (returning ctx.Err())
// only when ctx is cancelled. It NEVER skips: a message that cannot be
// handled blocks its partition (and is logged at ERROR every attempt)
// rather than being dropped, because a drop is silent data loss.
func (l *consumeLoop) retryUntilOK(ctx context.Context, p RetryPolicy, sleep sleepFunc, what string, msg kafkago.Message, op func() error) error {
	delay := p.Initial
	for attempt := 1; ; attempt++ {
		err := op()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		l.logger.ErrorContext(spanContextOf(ctx, err), l.name+" "+what+" failed; retrying the same message",
			"error", sanitizeErr(err), "partition", msg.Partition, "offset", msg.Offset,
			"attempt", attempt, "retry_in", delay)
		if err := sleep(ctx, delay); err != nil {
			return err
		}
		delay = p.next(delay)
	}
}
