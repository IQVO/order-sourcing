package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/claudioed/order-sourcing/internal/application/usecases"
)

// cancelHandshakeEnv is the vendor cancel handshake configuration (ADR 0023):
// VENDOR_CANCEL_HANDSHAKE (bool, default true since vendor-connectivity answers
// the request, ADR 0024) and VENDOR_CANCEL_ANSWER_TTL (Go duration, default 15m).
type cancelHandshakeEnv struct {
	enabled bool
	ttl     time.Duration
}

// loadCancelHandshake parses both variables; an invalid value refuses the start.
func loadCancelHandshake(env func(string) string) (cancelHandshakeEnv, error) {
	out := cancelHandshakeEnv{enabled: usecases.DefaultCancelHandshake, ttl: usecases.DefaultCancelAnswerTTL}
	if raw := env("VENDOR_CANCEL_HANDSHAKE"); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return cancelHandshakeEnv{}, fmt.Errorf("VENDOR_CANCEL_HANDSHAKE: %q is not a bool", raw)
		}
		out.enabled = b
	}
	if raw := env("VENDOR_CANCEL_ANSWER_TTL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return cancelHandshakeEnv{}, fmt.Errorf("VENDOR_CANCEL_ANSWER_TTL: %q is not a positive Go duration", raw)
		}
		out.ttl = d
	}
	return out, nil
}

// apply sets the handshake on the use-case dependencies.
func (c cancelHandshakeEnv) apply(d *usecases.Deps) {
	d.CancelHandshake, d.CancelAnswerTTL = c.enabled, c.ttl
}
