package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pb33f/libopenapi-validator/config"
	"github.com/pb33f/libopenapi-validator/schema_validation"
	"github.com/pb33f/libopenapi/datamodel/high/base"
)

// eventSchema is the body of the webhook of an event, as the spec describes it.
func eventSchema(t *testing.T, c *contract, event string) *base.Schema {
	t.Helper()
	item, ok := c.model.Webhooks.Get(event)
	if !ok || item.Post == nil {
		t.Fatalf("%s: no webhook %s with a POST", specFile, event)
	}
	media, ok := item.Post.RequestBody.Content.Get("application/json")
	if !ok {
		t.Fatalf("%s: the webhook %s has no JSON body", specFile, event)
	}
	return media.Schema.Schema()
}

func validEvent(c *contract, schema *base.Schema, body []byte) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ok, errs := schema_validation.NewSchemaValidator(config.WithFormatAssertions()).ValidateSchemaBytes(schema, body); !ok {
		return describe(errs)
	}
	return nil
}

// TestEventPayloadsMatchTheSpec checks that the bodies EventPayload writes, with the data
// the collector gives it (TripCompleted and ChargeCompleted, holding the API's objects as
// GET renders them: the golden files), are the events the spec's webhooks describe, and
// that the spec is strict enough to notice a change of them.
func TestEventPayloadsMatchTheSpec(t *testing.T) {
	c := specContract(t)
	golden := func(name string) json.RawMessage {
		b, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec // test file
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	at := time.Date(2026, 11, 30, 8, 12, 3, 456, time.UTC)
	test, err := testPayload("e2a5f0c4-7b1d-4c3e-9f2a-6d8b0e1c3a57", at)
	if err != nil {
		t.Fatal(err)
	}
	payloads := map[string][]byte{EventWebhookTest: test}
	for _, e := range []struct {
		event string
		data  any
	}{
		{EventTripCompleted, TripCompleted{VehicleID: car, Trip: golden("trip.json")}},
		{EventTripCompleted + " with its cost", TripCompleted{VehicleID: car, Trip: golden("trip-cost.json")}},
		{EventChargeCompleted, ChargeCompleted{VehicleID: car, Charge: golden("charge.json")}},
		{EventChargeCompleted + " with its cost", ChargeCompleted{VehicleID: car, Charge: golden("charge-cost.json")}},
	} {
		event, _, _ := strings.Cut(e.event, " ")
		b, err := EventPayload(event, at, e.data)
		if err != nil {
			t.Fatal(err)
		}
		payloads[e.event] = b
	}

	var described []string
	for event := range c.model.Webhooks.KeysFromOldest() {
		described = append(described, event)
	}
	slices.Sort(described)
	if want := []string{EventChargeCompleted, EventTripCompleted, EventWebhookTest}; !slices.Equal(described, want) {
		t.Errorf("%s describes the webhooks %v, want %v", specFile, described, want)
	}

	for name, body := range payloads {
		event, _, _ := strings.Cut(name, " ")
		schema := eventSchema(t, c, event)
		if errs := validEvent(c, schema, body); errs != nil {
			t.Errorf("%s does not match the webhook of %s:\n%s\n%s", name, specFile, strings.Join(errs, "\n"), body)
			continue
		}
		var doc any
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		var ms []mutation
		mutate(doc, func(v any) any { return v }, "$", &ms)
		for _, other := range []string{EventTripCompleted, EventChargeCompleted, EventWebhookTest} {
			if other != event {
				ms = append(ms, mutation{"$.type " + other, with(doc.(map[string]any), "type", other)})
			}
		}
		for _, m := range ms {
			b, err := json.Marshal(m.doc)
			if err != nil {
				t.Fatal(err)
			}
			if validEvent(c, schema, b) == nil {
				t.Errorf("%s: %s still matches the spec", name, m.what)
			}
		}
	}
}
