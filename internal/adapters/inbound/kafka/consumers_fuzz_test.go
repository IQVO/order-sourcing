package kafka_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"

	consumer "github.com/claudioed/order-sourcing/internal/adapters/inbound/kafka"
	"github.com/claudioed/order-sourcing/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

// Never-failing fakes. With them every outcome of a consumer is deterministic (not a CloudEvent,
// unrouted type, malformed payload, domain-refused payload, event stale for the aggregate), and the
// consumer contract is that those are logged and acknowledged (nil), or, when a dead-letter writer
// is wired, returned as the poison marker so the loop dead-letters at once. Any other error would
// make the run loop retry a message that can never succeed; a panic would kill the process.
type (
	fzDLQ        struct{}
	fzProjection struct{}
)

func (fzDLQ) WriteMessages(context.Context, ...kafkago.Message) error { return nil }
func (fzDLQ) Close() error                                            { return nil }

func (fzProjection) Apply(context.Context, report.Event) (bool, error) { return true, nil }

// fzPoison is the text of the consumer's poison marker (errPoison is unexported).
const fzPoison = "poison message"

// fzTypes are every full CloudEvents type the nine domain consumers route, plus two they must
// ignore. The fuzzer picks one by index so a mutated payload reaches every decode path, not just the
// "unrouted type" early return.
func fzTypes() []string {
	var out []string
	for _, th := range newFixture().h.Topics() {
		for typ := range th.Handlers {
			out = append(out, typ)
		}
	}
	slices.Sort(out)
	return append(out, "com.retailnetwork.commerce.somebody.else.Unrelated", "")
}

// fzOutcome checks one consumer outcome: nil, or (only when a DLQ is wired) the poison marker.
func fzOutcome(withDLQ bool, err error) bool {
	return err == nil || (withDLQ && strings.Contains(err.Error(), fzPoison))
}

// fzDomainConsumers builds one consumer per topic over a fresh in-memory store, with and without a
// dead-letter writer, so a fuzz input is always replayable from its bytes alone.
func fzDomainConsumers() (plain, withDLQ []*consumer.Consumer) {
	f := newFixture()
	for _, th := range f.h.Topics() {
		plain = append(plain, &consumer.Consumer{Name: th.Name, Topic: th.Topic, Handlers: th.Handlers, Logger: quiet()})
		withDLQ = append(withDLQ, &consumer.Consumer{Name: th.Name, Topic: th.Topic, Handlers: th.Handlers, Logger: quiet(), DLQ: fzDLQ{}})
	}
	return plain, withDLQ
}

func fzHandle(t *testing.T, raw []byte, what string) {
	t.Helper()
	ctx := context.Background()
	plain, withDLQ := fzDomainConsumers()
	for i := range plain {
		if err := plain[i].HandleMessage(ctx, raw); err != nil {
			t.Fatalf("%s consumer (no DLQ) returned %v for %s", plain[i].Name, err, what)
		}
		if err := withDLQ[i].HandleMessage(ctx, raw); !fzOutcome(true, err) {
			t.Fatalf("%s consumer (DLQ) returned %v for %s: want nil or the poison marker", withDLQ[i].Name, err, what)
		}
	}
	an := &consumer.AnalyticsConsumer{Projection: fzProjection{}, DLQ: fzDLQ{}, DLQTopic: consumer.AnalyticsDLQTopic, Logger: quiet()}
	if err := an.HandleMessage(ctx, kafkago.Message{Topic: consumer.OwnEventsTopic, Value: raw}); err != nil {
		t.Fatalf("analytics consumer returned %v for %s", err, what)
	}
}

func fzEnvelope(id, typ, subject string, data []byte) []byte {
	env := map[string]any{
		"specversion": "1.0", "id": id, "source": "/fuzz", "type": typ, "subject": subject,
		"time": "2026-10-22T14:00:00Z", "datacontenttype": "application/json",
	}
	if json.Valid(data) {
		env["data"] = json.RawMessage(data)
	} else {
		env["data"] = string(data)
	}
	b, err := json.Marshal(env)
	if err != nil {
		return nil
	}
	return b
}

// FuzzConsumersHandleEventData: a well-formed CloudEvents 1.0 envelope around ANY data payload never
// panics a consumer and never makes it return an error: deterministic problems are acknowledged, or
// (with a dead-letter writer) returned as the poison marker, never retried.
func FuzzConsumersHandleEventData(f *testing.F) {
	const pfx = "com.retailnetwork.commerce."
	types := fzTypes()
	idx := func(typ string) uint8 { return uint8(slices.Index(types, typ)) }
	placed := pfx + "customer-ordering.customerorder.CustomerOrderPlaced"
	f.Add(idx(placed), "evt-1", "ord-1", []byte(`{"orderId":"ord-1","destinationPostalPrefix":"30301","groups":[{"groupNo":1,"promiseId":"prm-1","tier":"TWO_DAY","witnessNodeId":"n1","deliverByLatest":"2026-10-25T00:00:00Z","lines":[{"lineNo":1,"catalogItemId":"cat-1","quantity":2}]}]}`))
	f.Add(idx(placed), "evt-2", "ord-2", []byte(`{"orderId":"","groups":[{"groupNo":-1,"lines":[]}]}`))
	f.Add(idx(placed), "evt-3", "ord-3", []byte(`{"orderId":"ord-3","groups":"x"}`))
	f.Add(idx(pfx+"customer-ordering.customerorder.CustomerOrderCancelled"), "evt-4", "ord-1", []byte(`{"orderId":"ord-1","reason":"CUSTOMER_REQUEST","groupNos":[1,1,-3]}`))
	f.Add(idx(pfx+"delivery-promise.promise.PromiseRevised"), "evt-5", "prm-1", []byte(`{"promiseId":"prm-1","revisionNo":0,"deliverByLatest":"nope"}`))
	f.Add(uint8(len(types)-2), "evt-6", "x", []byte(`null`))
	f.Add(uint8(len(types)-1), "", "", []byte(`[]`))
	for i := range types {
		f.Add(uint8(i), "evt-"+types[i], "sub-1", []byte(`{}`))
	}
	f.Fuzz(func(t *testing.T, typeIdx uint8, id, subject string, data []byte) {
		typ := types[int(typeIdx)%len(types)]
		raw := fzEnvelope(id, typ, subject, data)
		if raw == nil {
			t.Skip()
		}
		fzHandle(t, raw, "type "+typ+" data "+string(data))
	})
}

// FuzzConsumersHandleRawMessage: any bytes at all on a topic never panic a consumer and never make
// it return an error (a message that is not a CloudEvent is logged and skipped).
func FuzzConsumersHandleRawMessage(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`not json`))
	f.Add([]byte(`{"specversion":"1.0","id":"1","source":"/s","type":"com.retailnetwork.commerce.customer-ordering.customerorder.CustomerOrderPlaced"}`))
	f.Add([]byte(`{"specversion":"0.3","id":"1","source":"/s","type":"x"}`))
	f.Add([]byte{0x00, 0xff, '{'})
	own, err := cloudevents.New(cloudevents.Spec{ID: "evt-own", Entity: "assignment", EventName: "FulfillmentQueued", Subject: "asg-1",
		Time: time.Date(2026, 10, 22, 14, 0, 0, 0, time.UTC), Stream: "analytics", Version: 1, Data: map[string]any{"assignmentId": "asg-1"}})
	if err == nil {
		f.Add(own)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		fzHandle(t, raw, "raw "+string(raw))
	})
}
