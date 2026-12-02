package publish

import (
	"encoding/json"
	"testing"
)

const tripData = `{"vehicle_id":"` + vehicle + `","trip":{"distance_km":20,"start_position":{"latitude":45.7,"longitude":4.8},` +
	`"end_position":{"latitude":45.8,"longitude":4.9},"start_place":{"id":"p","name":"Home"},"end_place":null,` +
	`"start_address":"1 rue A, Lyon","end_address":null,"purpose_place":{"id":"p","name":"Home"},"cost":null}}`

const chargeData = `{"vehicle_id":"` + vehicle + `","charge":{"energy_soc_kwh":11.2,"position":{"latitude":45.8,"longitude":4.9},` +
	`"place":{"id":"p","name":"Home"},"address":"2 rue B"}}`

func TestSettledEvent(t *testing.T) {
	base := "runsten/vehicles/" + vehicle + "/"
	for name, tc := range map[string]struct {
		location         bool
		kind, data       string
		retained, stream string
		wantPayload      string // empty: the data as given
		absentWhenHidden []string
		keptWhenHidden   []string
		inObjectKey      string
	}{
		"trip, location published":   {true, KindTrip, tripData, base + "trip", base + "events/trip_completed", "", nil, nil, "trip"},
		"charge, location published": {true, KindCharge, chargeData, base + "charge", base + "events/charge_completed", "", nil, nil, "charge"},
		"trip, location withheld": {
			false, KindTrip, tripData, base + "trip", base + "events/trip_completed", "",
			[]string{"start_position", "end_position", "start_place", "end_place", "start_address", "end_address", "purpose_place"},
			[]string{"distance_km", "cost"},
			"trip",
		},
		"charge, location withheld": {
			false, KindCharge, chargeData, base + "charge", base + "events/charge_completed", "",
			[]string{"position", "place", "address"},
			[]string{"energy_soc_kwh"},
			"charge",
		},
	} {
		t.Run(name, func(t *testing.T) {
			retained, event, err := SettledEvent(broker(tc.location), vehicle, tc.kind, []byte(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			if retained.Topic != tc.retained || !retained.Retained || event.Topic != tc.stream || event.Retained {
				t.Errorf("retained %+v, event %+v", retained, event)
			}
			if retained.Payload != event.Payload {
				t.Errorf("payloads differ: %s, %s", retained.Payload, event.Payload)
			}
			if tc.location {
				if retained.Payload != tc.data {
					t.Errorf("payload %s, want it unchanged", retained.Payload)
				}
				return
			}
			var got struct {
				VehicleID string                     `json:"vehicle_id"`
				Trip      map[string]json.RawMessage `json:"trip"`
				Charge    map[string]json.RawMessage `json:"charge"`
			}
			if err := json.Unmarshal([]byte(retained.Payload), &got); err != nil {
				t.Fatal(err)
			}
			obj := got.Trip
			if tc.kind == KindCharge {
				obj = got.Charge
			}
			if got.VehicleID != vehicle {
				t.Errorf("vehicle_id %q", got.VehicleID)
			}
			for _, f := range tc.absentWhenHidden {
				if string(obj[f]) != "null" {
					t.Errorf("%s = %s, want null", f, obj[f])
				}
			}
			for _, f := range tc.keptWhenHidden {
				if _, ok := obj[f]; !ok {
					t.Errorf("%s dropped", f)
				}
			}
		})
	}
	if _, _, err := SettledEvent(broker(true), vehicle, "drive", []byte(tripData)); err == nil {
		t.Error("an unknown kind is refused")
	}
	if _, _, err := SettledEvent(broker(false), vehicle, KindTrip, []byte(`{"trip":1}`)); err == nil {
		t.Error("an object that is not one is refused")
	}
}

func TestRemoveSettled(t *testing.T) {
	msgs := RemoveSettled(broker(true), vehicle)
	if len(msgs) != 2 || msgs[0].Topic != "runsten/vehicles/"+vehicle+"/trip" || msgs[1].Topic != "runsten/vehicles/"+vehicle+"/charge" {
		t.Fatalf("%+v", msgs)
	}
	for _, m := range msgs {
		if m.Payload != "" || !m.Retained {
			t.Errorf("%+v", m)
		}
	}
}
