package main

import (
	"testing"
	"time"

	"github.com/claudioed/order-sourcing/internal/application/usecases"
)

func TestLoadCancelHandshake(t *testing.T) {
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	got, err := loadCancelHandshake(env(nil))
	if err != nil || !got.enabled || got.ttl != usecases.DefaultCancelAnswerTTL {
		t.Fatalf("defaults = %+v %v: on, 15m", got, err)
	}
	got, err = loadCancelHandshake(env(map[string]string{"VENDOR_CANCEL_HANDSHAKE": "false"}))
	if err != nil || got.enabled {
		t.Fatalf("an explicit false turns the handshake off: %+v %v", got, err)
	}
	got, err = loadCancelHandshake(env(map[string]string{"VENDOR_CANCEL_HANDSHAKE": "true", "VENDOR_CANCEL_ANSWER_TTL": "2m"}))
	if err != nil || !got.enabled || got.ttl != 2*time.Minute {
		t.Fatalf("set = %+v %v", got, err)
	}
	var d usecases.Deps
	got.apply(&d)
	if !d.CancelHandshake || d.CancelAnswerTTL != 2*time.Minute {
		t.Fatalf("apply = %+v", d)
	}
	for _, kv := range []map[string]string{{"VENDOR_CANCEL_HANDSHAKE": "maybe"}, {"VENDOR_CANCEL_ANSWER_TTL": "soon"}, {"VENDOR_CANCEL_ANSWER_TTL": "0s"}} {
		if _, err := loadCancelHandshake(env(kv)); err == nil {
			t.Fatalf("%v must refuse the start", kv)
		}
	}
}
