package features_test

import "github.com/cucumber/godog"

// registerCancelHandshakeSteps holds the switch of the vendor cancel handshake
// (VENDOR_CANCEL_HANDSHAKE, ADR 0023). The world starts every scenario with it
// off, the shipped default, so the scenarios that do not name it pin the
// immediate cancel.
func registerCancelHandshakeSteps(sc *godog.ScenarioContext, w *world) {
	sc.Step(`^the vendor cancel handshake is on$`, func() error {
		w.deps.CancelHandshake = true
		return nil
	})
}
