package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"
)

// TestEventObjects: a trip or a charge rendered outside a request is the API's object,
// byte for byte, cost and place included.
func TestEventObjects(t *testing.T) {
	e, c := readerEnv(t)
	base := e.api.URL + "/api/v1/vehicles/" + car
	at := func(id string) time.Time {
		t.Helper()
		v, err := time.Parse(time.RFC3339Nano, id)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name, path string
		render     func(context.Context, string, string, time.Time) (json.RawMessage, error)
		id         string
	}{
		{"trip", "/trips/", e.server.TripObject, "2026-09-28T07:01:00.000000Z"},
		{"charge", "/charges/", e.server.ChargeObject, evening},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := get(t, noFollow(), base+tc.path+tc.id, c)
			if resp.status != http.StatusOK {
				t.Fatalf("status %d: %s", resp.status, body)
			}
			got, err := tc.render(t.Context(), account, car, at(tc.id))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(append(got, '\n'), []byte(body)) {
				t.Errorf("object:\n%s\nAPI:\n%s", got, body)
			}
			if tc.name == "charge" && !bytes.Contains(got, []byte(`"cost":{`)) {
				t.Errorf("no cost: %s", got)
			}
			for _, miss := range []struct{ account, vehicle, id string }{
				{account, car, "2020-01-01T00:00:00Z"},
				{"other", car, tc.id},
				{account, foreign, tc.id},
			} {
				if _, err := tc.render(t.Context(), miss.account, miss.vehicle, at(miss.id)); !errors.Is(err, ErrNotFound) {
					t.Errorf("%+v: %v", miss, err)
				}
			}
		})
	}
}
