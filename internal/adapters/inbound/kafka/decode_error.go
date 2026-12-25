package kafka

import (
	"encoding/json"
	"errors"
	"fmt"

	ce "github.com/cloudevents/sdk-go/v2/event"

	"github.com/claudioed/order-sourcing/internal/adapters/kafka/cloudevents"
)

// Decode errors are logged, recorded on spans and written to the dead-letter
// headers, so they must never quote what was received. The CloudEvents SDK's
// DataAs error embeds the whole payload, and encoding/json and time errors
// quote values; these helpers keep the shape of the failure only.

// decodeCause describes why the data of e does not decode into T, naming at
// most the field and the Go type expected.
func decodeCause[T any](e ce.Event) error {
	var v T
	err := json.Unmarshal(e.Data(), &v)
	var typeErr *json.UnmarshalTypeError
	var syntaxErr *json.SyntaxError
	switch {
	case errors.As(err, &typeErr):
		return fmt.Errorf("data field %q does not hold a %s", typeErr.Field, typeErr.Type)
	case errors.As(err, &syntaxErr):
		return fmt.Errorf("data is not valid JSON at offset %d", syntaxErr.Offset)
	default:
		return errors.New("data does not decode into the expected fields")
	}
}

// envelopeCause is the loggable form of a cloudevents.Decode error.
func envelopeCause(err error) error {
	if errors.Is(err, cloudevents.ErrNotCloudEvent) {
		return cloudevents.ErrNotCloudEvent
	}
	return errors.New("the message could not be decoded")
}
