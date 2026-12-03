package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// The events a webhook receives, described in the OpenAPI's webhooks (ADR 0056 §2): the
// envelope of Standard Webhooks that EventPayload writes, its data holding the very
// objects of the API. These types describe the body only: EventPayload and the collector
// build it from the objects as GET renders them (TestEventPayloadsMatchTheSpec).

// TripCompleted is the data of a trip.completed: Trip is the object TripObject renders.
type TripCompleted struct {
	VehicleID string          `json:"vehicle_id"`
	Trip      json.RawMessage `json:"trip"`
}

// ChargeCompleted is the data of a charge.completed: Charge is the object ChargeObject
// renders.
type ChargeCompleted struct {
	VehicleID string          `json:"vehicle_id"`
	Charge    json.RawMessage `json:"charge"`
}

type webhookEventTripCompletedJSON struct {
	Type      string                            `json:"type" enum:"trip.completed"`
	Timestamp time.Time                         `json:"timestamp" pattern:"Z$" doc:"When the event was queued, to the second; the same at every attempt."`
	Data      webhookEventTripCompletedDataJSON `json:"data"`
}

type webhookEventTripCompletedDataJSON struct {
	VehicleID string   `json:"vehicle_id" format:"uuid"`
	Trip      tripJSON `json:"trip" doc:"The trip as GET /vehicles/{vehicle}/trips/{id} returns it when the event is queued. Its addresses are null when they were not looked up yet: read the trip again to have them."`
}

type webhookEventChargeCompletedJSON struct {
	Type      string                              `json:"type" enum:"charge.completed"`
	Timestamp time.Time                           `json:"timestamp" pattern:"Z$" doc:"When the event was queued, to the second; the same at every attempt."`
	Data      webhookEventChargeCompletedDataJSON `json:"data"`
}

type webhookEventChargeCompletedDataJSON struct {
	VehicleID string     `json:"vehicle_id" format:"uuid"`
	Charge    chargeJSON `json:"charge" doc:"The charge as GET /vehicles/{vehicle}/charges/{id} returns it when the event is queued. Its address is null when it was not looked up yet: read the charge again to have it."`
}

type webhookEventTestJSON struct {
	Type      string                   `json:"type" enum:"webhook.test"`
	Timestamp time.Time                `json:"timestamp" pattern:"Z$" doc:"When the test was asked for, to the second."`
	Data      webhookEventTestDataJSON `json:"data"`
}

type webhookEventTestDataJSON struct {
	WebhookID string `json:"webhook_id" format:"uuid" doc:"The webhook the test was asked for."`
}

// webhookEvents are the events of the OpenAPI's webhooks, by type.
var webhookEvents = []struct {
	event, operation, summary, description string
	body                                   reflect.Type
}{
	{
		EventTripCompleted, "tripCompleted", "A trip was settled",
		"Posted once a trip observed or reconstructed is settled, to each enabled webhook that wants trip.completed. " +
			"Imported trips are never posted.",
		reflect.TypeFor[webhookEventTripCompletedJSON](),
	},
	{
		EventChargeCompleted, "chargeCompleted", "A charge was settled",
		"Posted once a charge observed or reconstructed is settled, and can no longer resume, to each enabled webhook " +
			"that wants charge.completed. Imported charges are never posted.",
		reflect.TypeFor[webhookEventChargeCompletedJSON](),
	},
	{
		EventWebhookTest, "webhookTest", "A test",
		"Posted to one webhook when the user asks for it (POST /webhooks/{id}/test).",
		reflect.TypeFor[webhookEventTestJSON](),
	},
}

// webhookDelivery is what every delivery shares, after the event's own description.
const webhookDelivery = " Signed as Standard Webhooks sign: the signature covers webhook-id, webhook-timestamp and the " +
	"body as sent. A delivery that fails is sent again, with the same webhook-id and body, for about three days: an " +
	"event may arrive more than once, and out of order."

// registerWebhookEvents describes the events in the OpenAPI's webhooks, their bodies as
// components (WebhookEvent…).
func registerWebhookEvents(api huma.API) {
	oapi := api.OpenAPI()
	if oapi.Webhooks == nil {
		oapi.Webhooks = map[string]*huma.PathItem{}
	}
	header := func(name, pattern, doc string) *huma.Param {
		return &huma.Param{
			Name: name, In: "header", Required: true, Description: doc,
			Schema: &huma.Schema{Type: huma.TypeString, Pattern: pattern},
		}
	}
	params := []*huma.Param{
		header("webhook-id", "", "The delivery's ID, the same at every attempt: a receiver ignores one it has handled."),
		header("webhook-timestamp", "^[0-9]+$", "The time of this attempt, in Unix seconds: a receiver refuses one too far "+
			"from its clock."),
		header("webhook-signature", "^v1,", "`v1,` and the HMAC-SHA256 of `{webhook-id}.{webhook-timestamp}.{body}` in "+
			"base64, keyed with the secret without its `whsec_` prefix, decoded from base64; during a rotation, one per "+
			"secret, separated by spaces."),
	}
	for _, e := range webhookEvents {
		schema := oapi.Components.Schemas.Schema(e.body, true, "")
		oapi.Webhooks[e.event] = &huma.PathItem{Post: &huma.Operation{
			OperationID: e.operation,
			Summary:     e.summary,
			Description: e.description + webhookDelivery,
			Tags:        []string{"webhooks"},
			// No security scheme: the receiver checks the signature, which the parameters describe.
			Security:   []map[string][]string{},
			Parameters: params,
			RequestBody: &huma.RequestBody{
				Required: true,
				Content:  map[string]*huma.MediaType{"application/json": {Schema: schema}},
			},
			Responses: map[string]*huma.Response{
				"2XX": {Description: "Received. The receiver answers within 10 seconds, and does the slow work afterwards: " +
					"any other answer, a redirection included, is a failure, and the delivery is sent again."},
				strconv.Itoa(http.StatusGone): {Description: "The address is gone: the delivery is not sent again, the " +
					"webhook is disabled, and nothing more is posted to it until the user enables it again."},
			},
		}}
	}
}
