package kafka

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

// The topic wait (ADR 0025) is a busy loop only in shape: it must exit the
// moment every topic exists, keep retrying while it does not (no upper
// bound), log the wait at most every ~10 s, and turn a cancelled context
// into a clean stop. lazyReader must defer the reader, and so the group
// join, which happens inside kafkago.NewReader, until after the wait.

// probeStub scripts what the broker answers and counts the polls.
type probeStub struct {
	calls  int
	answer func(call int) (map[string]bool, error)
}

func (p *probeStub) probe(_ context.Context, _, _ []string) (map[string]bool, error) {
	p.calls++
	return p.answer(p.calls)
}

// sleepStub records the backoff delays without sleeping.
type sleepStub struct{ delays []time.Duration }

func (s *sleepStub) sleep(_ context.Context, d time.Duration) error {
	s.delays = append(s.delays, d)
	return nil
}

func waitWithProbe(topics []string, probe func(int) (map[string]bool, error)) (topicWait, *probeStub, *sleepStub) {
	stub := &probeStub{answer: probe}
	s := &sleepStub{}
	return topicWait{
		brokers: []string{"b:9092"}, topics: topics,
		logger: quietLogger(), probe: stub.probe, sleep: s.sleep, logEvery: time.Hour,
	}, stub, s
}

func TestTopicWaitReturnsOnceEveryTopicExists(t *testing.T) {
	w, probe, sleeps := waitWithProbe([]string{"t"}, func(int) (map[string]bool, error) {
		return map[string]bool{"t": true}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := w.await(ctx); err != nil {
		t.Fatalf("await = %v, want nil", err)
	}
	if probe.calls != 1 || len(sleeps.delays) != 0 {
		t.Fatalf("calls=%d sleeps=%v, want 1 poll and no sleep", probe.calls, sleeps.delays)
	}
}

func TestTopicWaitRetriesUntilTheTopicAppears(t *testing.T) {
	w, probe, sleeps := waitWithProbe([]string{"t"}, func(call int) (map[string]bool, error) {
		if call < 4 {
			return nil, nil // missing on the first three polls
		}
		return map[string]bool{"t": true}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := w.await(ctx); err != nil {
		t.Fatalf("await = %v, want nil", err)
	}
	if probe.calls != 4 {
		t.Fatalf("polls = %d, want 4", probe.calls)
	}
	want := []time.Duration{topicWaitInitial, 2 * topicWaitInitial, 4 * topicWaitInitial}
	if len(sleeps.delays) != len(want) {
		t.Fatalf("delays = %v, want %v", sleeps.delays, want)
	}
	for i := range want {
		if sleeps.delays[i] != want[i] {
			t.Fatalf("delay %d = %v, want %v (doubling backoff)", i, sleeps.delays[i], want[i])
		}
	}
}

// A consumer subscribed to several topics (the projector) waits for ALL of
// them: one present topic must not release the join.
func TestTopicWaitWaitsForEveryTopicOfAMultiTopicConsumer(t *testing.T) {
	w, probe, _ := waitWithProbe([]string{"a", "b"}, func(call int) (map[string]bool, error) {
		switch {
		case call < 3:
			return map[string]bool{"a": true}, nil // b still missing
		default:
			return map[string]bool{"a": true, "b": true}, nil
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := w.await(ctx); err != nil {
		t.Fatalf("await = %v, want nil", err)
	}
	if probe.calls != 3 {
		t.Fatalf("polls = %d, want 3 (released only once BOTH topics existed)", probe.calls)
	}
}

func TestTopicWaitBackoffIsCapped(t *testing.T) {
	w, _, sleeps := waitWithProbe([]string{"t"}, func(int) (map[string]bool, error) { return nil, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_ = w.await(ctx) // never succeeds; the timeout ends it
	if len(sleeps.delays) == 0 {
		t.Fatal("no sleeps recorded")
	}
	for _, d := range sleeps.delays {
		if d > topicWaitMax {
			t.Fatalf("delay %v exceeds the cap %v", d, topicWaitMax)
		}
	}
}

func TestTopicWaitSurvivesProbeErrorsAndExitsCleanOnCancel(t *testing.T) {
	w, probe, _ := waitWithProbe([]string{"t"}, func(int) (map[string]bool, error) {
		return nil, errors.New("broker unreachable") // e.g. broker down at boot
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := w.await(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("await = %v, want the context error (clean exit, never a hard failure)", err)
	}
	if probe.calls < 2 {
		t.Fatalf("polls = %d, want retries despite probe errors", probe.calls)
	}
}

func TestTopicWaitCancelledContextIsACleanStop(t *testing.T) {
	// The sleep is real: the cancellation must cut it short.
	w := topicWait{
		brokers: []string{"b:9092"}, topics: []string{"t"}, logger: quietLogger(),
		probe:    func(context.Context, []string, []string) (map[string]bool, error) { return nil, nil },
		logEvery: time.Hour,
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	if err := w.await(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("await = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("await took %v; cancellation must cut the sleep short", elapsed)
	}
}

func TestTopicWaitLogsTheMissingTopicsAtMostEveryLogEvery(t *testing.T) {
	logs := &bytes.Buffer{}
	w := topicWait{
		brokers: []string{"b:9092"}, topics: []string{"t"}, logger: slog.New(slog.NewTextHandler(logs, nil)),
		probe:    func(context.Context, []string, []string) (map[string]bool, error) { return nil, nil },
		sleep:    func(context.Context, time.Duration) error { return nil },
		logEvery: time.Hour, // one log for the first miss, none after
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_ = w.await(ctx)
	n := strings.Count(logs.String(), "consumed topics do not exist yet")
	if n != 1 {
		t.Fatalf("logged %d times, want exactly 1 (first miss; then at most once per logEvery)", n)
	}
	if !strings.Contains(logs.String(), "missing_topics=[t]") {
		t.Fatalf("log line does not name the missing topic: %s", logs.String())
	}
}

func TestTopicWaitZeroValueIsANoop(t *testing.T) {
	// Struct-literal consumers (every unit test) must not wait.
	w := topicWait{}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := w.await(ctx); err != nil {
		t.Fatalf("await = %v, want nil", err)
	}
	if time.Since(start) > 10*time.Millisecond {
		t.Fatal("zero-value wait slept; it must be a no-op")
	}
}

type closeSpy struct{ closed bool }

func (c *closeSpy) FetchMessage(context.Context) (kafkago.Message, error) {
	return kafkago.Message{}, nil
}
func (c *closeSpy) CommitMessages(context.Context, ...kafkago.Message) error { return nil }
func (c *closeSpy) Close() error                                             { c.closed = true; return nil }

func TestLazyReaderDefersTheReaderAndPrefersTheInjectedOne(t *testing.T) {
	l := &lazyReader{cfg: readerConfig([]string{"b:9092"}, "t", "g")}
	if err := l.close(nil); err != nil {
		t.Fatalf("close before open = %v, want nil (nothing to release)", err)
	}
	spy := &closeSpy{}
	if got := l.open(spy); got != Reader(spy) {
		t.Fatalf("open(injected) = %T, want the injected reader untouched", got)
	}
	if err := l.close(spy); err != nil || !spy.closed {
		t.Fatalf("close(injected) = %v closed=%v, want the injected reader closed", err, spy.closed)
	}
}

func TestLazyReaderBuildsOneRealReader(t *testing.T) {
	// A real kafkago.Reader starts joining a group in NewReader; the point
	// here is only that open builds exactly one reader and close releases it.
	l := &lazyReader{cfg: readerConfig([]string{"127.0.0.1:1"}, "lazy-reader-t", "g")}
	r1 := l.open(nil)
	if r1 == nil {
		t.Fatal("open built no reader")
	}
	if r2 := l.open(nil); r2 != r1 {
		t.Fatal("open built a second reader; it must build exactly one")
	}
	if err := l.close(nil); err != nil {
		t.Fatalf("close = %v, want nil", err)
	}
}

func TestMissingTopicsNamesOnlyTheAbsentOnes(t *testing.T) {
	got := missingTopics([]string{"a", "b"}, map[string]bool{"b": true})
	if len(got) != 1 || got[0] != "a" {
		t.Fatalf("missingTopics = %v, want [a]", got)
	}
}

// ADR 0025: the group join starts inside kafkago.NewReader, so no
// constructor may build the reader; Run does, after the wait.
func TestConstructorsDeferTheReaderAndTheGroupJoin(t *testing.T) {
	c := NewConsumer("orders", []string{"127.0.0.1:1"}, "t.events", "group-from-env", nil, nil)
	if c.Reader != nil {
		t.Fatalf("NewConsumer built a reader (%T); the join would start before the topic wait", c.Reader)
	}
	if c.reader.cfg.Topic != "t.events" || c.reader.cfg.GroupID != "group-from-env" || len(c.wait.topics) != 1 || c.wait.topics[0] != "t.events" {
		t.Fatalf("lazy reader cfg=%+v wait topics=%v", c.reader.cfg.Topic, c.wait.topics)
	}
	_ = c.Close() // before Run: nothing to release but the DLQ writer

	a := NewAnalyticsConsumer([]string{"127.0.0.1:1"}, []string{"t.a", "t.b"}, "t.dlq", "group-x", &fakeProjection{}, nil)
	if a.Reader != nil {
		t.Fatalf("NewAnalyticsConsumer built a reader (%T)", a.Reader)
	}
	if len(a.wait.topics) != 2 || a.wait.topics[0] != "t.a" || a.wait.topics[1] != "t.b" {
		t.Fatalf("the projector must wait for ALL its topics, got %v", a.wait.topics)
	}
	_ = a.Close()
}
