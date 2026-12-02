package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"runsten/internal/api"
	"runsten/internal/catalog"
	"runsten/internal/core"
	"runsten/internal/platform/clock"
	"runsten/internal/publish"
	"runsten/internal/store"
)

// releaseStore keeps the publish cursors and queues the webhooks' deliveries (store.Store).
type releaseStore interface {
	SettledEvents(ctx context.Context, accountID, vehicleID string) (store.Settled, error)
	ReleaseEvents(ctx context.Context, accountID, vehicleID string, settled store.Settled, events []store.Released, at time.Time) (bool, error)
}

// eventObjects renders a trip or a charge as the API does (api.Server).
type eventObjects interface {
	TripObject(ctx context.Context, accountID, vehicleID string, detectedAt time.Time) (json.RawMessage, error)
	ChargeObject(ctx context.Context, accountID, vehicleID string, detectedAt time.Time) (json.RawMessage, error)
}

// eventPublisher hands a trip or a charge settled to the account's MQTT broker
// (mqtt.Publisher.PublishEvent).
type eventPublisher interface {
	PublishEvent(ctx context.Context, accountID, vehicleID, kind string, data []byte) error
}

// releaser implements collector.Releaser (ADR 0056 §5, §8): the trips and charges a
// vehicle's derivation settled since its publish cursor are queued for the account's
// webhooks, each payload the API's object in Standard Webhooks' envelope, built once;
// and, once the cursor has moved, handed to the account's MQTT broker, as the event's
// data alone.
type releaser struct {
	st      releaseStore
	objects eventObjects
	mqtt    eventPublisher // nil: no broker is served
	clk     clock.Clock
	log     *slog.Logger
}

// tripCompleted and chargeCompleted are the data of the events.
type tripCompleted struct {
	VehicleID string          `json:"vehicle_id"`
	Trip      json.RawMessage `json:"trip"`
}

type chargeCompleted struct {
	VehicleID string          `json:"vehicle_id"`
	Charge    json.RawMessage `json:"charge"`
}

// broker is an event for the account's broker: its kind and its data.
type broker struct {
	kind string
	data []byte
}

// Release implements collector.Releaser. An event the API no longer finds (the
// account's limits hide it) is passed over; any other failure releases nothing, and the
// next pass tries again from the same cursor. The broker gets its events after the
// cursor moved: at most once, as MQTT has no queue.
func (r releaser) Release(ctx context.Context, accountID, vehicleID string, withheld bool) error {
	settled, err := r.st.SettledEvents(ctx, accountID, vehicleID)
	if err != nil {
		return fmt.Errorf("settled events: %w", err)
	}
	if !settled.Due() {
		return nil
	}
	now := r.clk.Now()
	toBroker := settled.Broker && r.mqtt != nil
	var events []store.Released
	var forBroker []broker
	if !withheld {
		for _, kind := range []struct {
			event, mqtt string
			at          []time.Time
			data        func(context.Context, time.Time) (any, error)
		}{
			{api.EventTripCompleted, publish.KindTrip, settled.Trips, func(ctx context.Context, at time.Time) (any, error) {
				o, err := r.objects.TripObject(ctx, accountID, vehicleID, at)
				return tripCompleted{VehicleID: vehicleID, Trip: o}, err //nolint:wrapcheck // wrapped by Release, ErrNotFound tested
			}},
			{api.EventChargeCompleted, publish.KindCharge, settled.Charges, func(ctx context.Context, at time.Time) (any, error) {
				o, err := r.objects.ChargeObject(ctx, accountID, vehicleID, at)
				return chargeCompleted{VehicleID: vehicleID, Charge: o}, err //nolint:wrapcheck // wrapped by Release, ErrNotFound tested
			}},
		} {
			wanted := settled.Wanted[kind.event]
			if !wanted && !toBroker {
				continue
			}
			for _, at := range kind.at {
				data, err := kind.data(ctx, at)
				if errors.Is(err, api.ErrNotFound) {
					continue
				}
				if err != nil {
					return fmt.Errorf("%s object: %w", kind.event, err)
				}
				if wanted {
					payload, err := api.EventPayload(kind.event, now, data)
					if err != nil {
						return err //nolint:wrapcheck // names the event
					}
					events = append(events, store.Released{Type: kind.event, Payload: payload})
				}
				if toBroker {
					b, err := json.Marshal(data)
					if err != nil {
						return fmt.Errorf("%s data: %w", kind.event, err)
					}
					forBroker = append(forBroker, broker{kind.mqtt, b})
				}
			}
		}
	}
	moved, err := r.st.ReleaseEvents(ctx, accountID, vehicleID, settled, events, now)
	if err != nil {
		return fmt.Errorf("release events: %w", err)
	}
	if !moved {
		return nil // another collector moved the cursor: the events are its own to hand on
	}
	if len(events) > 0 {
		r.log.Info("webhook events queued", "account", accountID, "vehicle", vehicleID, "events", len(events))
	}
	var errs []error
	for _, e := range forBroker {
		if err := r.mqtt.PublishEvent(ctx, accountID, vehicleID, e.kind, e.data); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("publish events: %w", err)
	}
	return nil
}

// eventServer is the API's server the events' objects are rendered by, on the
// collector's store, catalog and current states (the deriver, for the model in effect):
// the same reads as runsten-api's, which an extension
// completes with its Limits (extensions.objects). The addresses are those of the store
// when the instance has a geocoder (RUNSTEN_GEOCODER_URL), as runsten-api's; none
// otherwise. It serves nothing: only TripObject and ChargeObject are called.
func eventServer(st *store.Store, states api.States, cat *catalog.Catalog, geocoder bool, clk clock.Clock, log *slog.Logger) *api.Server {
	var addresses api.Addresses
	if geocoder {
		addresses = st
	}
	return api.New(api.Config{
		Reader: st, States: states, Settings: st, Models: st, Costs: st, Marks: st, Addresses: addresses,
		Catalog: cat, Params: core.DefaultParams(), CostParams: core.DefaultCostParams(),
		CapacityParams: core.DefaultCapacityParams(), Clock: clk, Log: log,
	})
}
