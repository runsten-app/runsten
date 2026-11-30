package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"runsten/internal/auth"
)

// TripObject is the account's vehicle's trip detected at detectedAt, as
// GET /vehicles/{vehicle}/trips/{id} answers it, cost and purpose included, rendered
// outside a request: the payload of a webhook (ADR 0056), which must never differ from
// the API's object. The same operation builds both. ErrNotFound without the vehicle or
// the trip, or a trip the account's limits hide.
func (s *Server) TripObject(ctx context.Context, accountID, vehicleID string, detectedAt time.Time) (json.RawMessage, error) {
	return object(s.getTrip(asAccount(ctx, accountID), eventFor(vehicleID, detectedAt)))
}

// ChargeObject is the account's vehicle's charge detected at detectedAt, as
// GET /vehicles/{vehicle}/charges/{id} answers it, as TripObject.
func (s *Server) ChargeObject(ctx context.Context, accountID, vehicleID string, detectedAt time.Time) (json.RawMessage, error) {
	return object(s.getCharge(asAccount(ctx, accountID), eventFor(vehicleID, detectedAt)))
}

// asAccount reads as the account: the operations read it from the session.
func asAccount(ctx context.Context, accountID string) context.Context {
	return context.WithValue(ctx, sessionKey{}, auth.Session{AccountID: accountID})
}

func eventFor(vehicleID string, detectedAt time.Time) *eventInput {
	return &eventInput{Vehicle: vehicleID, ID: detectedAt.UTC().Format(idFormat)}
}

// object encodes an operation's answer as huma does, its 404 ErrNotFound.
func object[T any](out *body[T], err error) (json.RawMessage, error) {
	var e *errorJSON
	switch {
	case errors.As(err, &e) && e.status == http.StatusNotFound:
		return nil, ErrNotFound
	case err != nil:
		return nil, fmt.Errorf("event object: %w", err)
	}
	b, err := json.Marshal(out.Body)
	if err != nil {
		return nil, fmt.Errorf("event object: %w", err)
	}
	return b, nil
}
