package publish

import (
	"encoding/json"
	"fmt"
)

// The settled events a broker gets (ADR 0056 §8): a trip or a charge, once settled.
// Each is the `data` of the webhook's event, the API's object around the vehicle's ID:
// published retained under the kind's topic (the last one settled), and not retained
// under events/<kind>_completed (each one, while connected: MQTT has no queue).
const (
	KindTrip   = "trip"
	KindCharge = "charge"
)

// locationFields are, by kind, the fields of the API's object that tell where: the
// positions, their places and their addresses. A broker that does not publish the
// location gets them null. False: an unknown kind.
func locationFields(kind string) ([]string, bool) {
	switch kind {
	case KindTrip:
		return []string{"start_position", "end_position", "start_place", "end_place", "start_address", "end_address", "purpose_place"}, true
	case KindCharge:
		return []string{"position", "place", "address"}, true
	}
	return nil, false
}

// SettledTopic is where the last event of the kind is retained.
func SettledTopic(b Broker, vehicleID, kind string) string {
	return b.TopicPrefix + "/vehicles/" + vehicleID + "/" + kind
}

// SettledEvent builds the two messages of an event of the kind (KindTrip or KindCharge),
// data being {"vehicle_id": …, "<kind>": the API's object}: the retained one, and the
// one of the stream, not retained. Without PublishLocation, the object's location
// fields are null.
func SettledEvent(b Broker, vehicleID, kind string, data []byte) (retained, event Message, err error) {
	hidden, ok := locationFields(kind)
	if !ok {
		return retained, event, fmt.Errorf("unknown kind %q", kind)
	}
	if !b.PublishLocation {
		if data, err = withoutLocation(data, kind, hidden); err != nil {
			return retained, event, err
		}
	}
	retained = Message{Topic: SettledTopic(b, vehicleID, kind), Payload: string(data), Retained: true}
	event = Message{Topic: b.TopicPrefix + "/vehicles/" + vehicleID + "/events/" + kind + "_completed", Payload: string(data)}
	return retained, event, nil
}

// RemoveSettled empties the vehicle's retained last trip and last charge.
func RemoveSettled(b Broker, vehicleID string) []Message {
	return []Message{
		{Topic: SettledTopic(b, vehicleID, KindTrip), Retained: true},
		{Topic: SettledTopic(b, vehicleID, KindCharge), Retained: true},
	}
}

// withoutLocation sets the hidden fields of data's object of the kind to null.
func withoutLocation(data []byte, kind string, hidden []string) ([]byte, error) {
	var outer map[string]json.RawMessage
	if err := json.Unmarshal(data, &outer); err != nil {
		return nil, fmt.Errorf("%s event: %w", kind, err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(outer[kind], &obj); err != nil {
		return nil, fmt.Errorf("%s event's %s: %w", kind, kind, err)
	}
	for _, f := range hidden {
		if _, ok := obj[f]; ok {
			obj[f] = json.RawMessage("null")
		}
	}
	inner, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("%s event: %w", kind, err)
	}
	outer[kind] = inner
	out, err := json.Marshal(outer)
	if err != nil {
		return nil, fmt.Errorf("%s event: %w", kind, err)
	}
	return out, nil
}
