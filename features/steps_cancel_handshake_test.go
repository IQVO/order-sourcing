package features_test

import (
	"github.com/cucumber/godog"

	"github.com/claudioed/order-sourcing/internal/application/usecases"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
)

const vendorPurchaseOrderPrefix = "com.retailnetwork.partner.vendor-connectivity.purchaseorder."

// registerCancelHandshakeSteps holds the switch of the vendor cancel handshake
// (VENDOR_CANCEL_HANDSHAKE, ADR 0023) and the vendor's answers to a cancel
// request. The world starts every scenario with the handshake off, so the
// scenarios that do not name it pin the immediate cancel; the binary's own
// default (on, cmd/api) is what cancel_handshake_default.feature runs with.
func registerCancelHandshakeSteps(sc *godog.ScenarioContext, w *world) {
	sc.Step(`^the vendor cancel handshake is on$`, func() error {
		w.deps.CancelHandshake = true
		return nil
	})
	// The binary's defaults, read from the constants cmd/api starts from, so
	// the default-configuration scenarios cannot drift from what ships.
	sc.Step(`^the vendor cancel handshake has its default configuration$`, func() error {
		w.deps.CancelHandshake, w.deps.CancelAnswerTTL = usecases.DefaultCancelHandshake, usecases.DefaultCancelAnswerTTL
		return nil
	})
	// event is the CloudEvents id, so the same id replays a redelivery.
	sc.Step(`^the vendor (cancels|refuses to cancel) the purchase order of release (\d+) as event "([^"]*)"$`, func(how string, no int, event string) error {
		granted := how == "cancels"
		typ := vendorPurchaseOrderPrefix + "PurchaseOrderCancelRefused"
		if granted {
			typ = vendorPurchaseOrderPrefix + "PurchaseOrderCancelled"
		}
		return w.onOnly(func(id assignment.ID) error {
			_, err := usecases.NewAnswerCancelRequest(w.deps).Execute(w.ctx(), usecases.AnswerCancelRequestCommand{
				Meta: usecases.Meta{EventID: event, EventType: typ}, AssignmentID: id, ReleaseNo: no, Granted: granted,
			})
			return err
		})
	})
}
