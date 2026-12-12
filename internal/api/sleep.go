package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// The idle time a user may set before a vehicle's sleep window opens, in whole minutes
// (the store's column checks these bounds too).
const (
	MinIdleBeforeSleepMinutes = 3
	MaxIdleBeforeSleepMinutes = 30
)

// VehicleSleep writes the idle time before a vehicle's sleep window (*store.Store).
type VehicleSleep interface {
	// SetVehicleIdleBeforeSleep writes the idle time in minutes, 0 to reset it to the
	// source's default; ErrNotFound without such a vehicle in the account.
	SetVehicleIdleBeforeSleep(ctx context.Context, accountID, vehicleID string, minutes int) error
}

type vehicleSleepJSON struct {
	IdleBeforeSleepMinutes *int `json:"idle_before_sleep_minutes" minimum:"3" maximum:"30" doc:"Whole minutes the vehicle stands parked and awake before its sleep window opens, between 3 and 30. null resets it to the default (3 minutes)."`
}

type vehicleSleepInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	Body    vehicleSleepJSON
}

// idleBeforeSleepOf checks the idle time given and gives it as stored: whole minutes, 0
// for the default.
func idleBeforeSleepOf(given *int) (int, error) {
	if given == nil {
		return 0, nil
	}
	if *given < MinIdleBeforeSleepMinutes || *given > MaxIdleBeforeSleepMinutes {
		return 0, invalidBody("idle_before_sleep_minutes", fmt.Sprintf("must be between %d and %d", MinIdleBeforeSleepMinutes, MaxIdleBeforeSleepMinutes))
	}
	return *given, nil
}

func (s *Server) putSleep(ctx context.Context, in *vehicleSleepInput) (*body[vehicleJSON], error) {
	minutes, err := idleBeforeSleepOf(in.Body.IdleBeforeSleepMinutes)
	if err != nil {
		return nil, err
	}
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	if !providerJSON(v.Provider).tesla() {
		return nil, apiError(http.StatusConflict, codeNotTesla, "only a Tesla has a sleep window")
	}
	switch err := s.Sleep.SetVehicleIdleBeforeSleep(ctx, sessionFrom(ctx).AccountID, v.ID, minutes); {
	case errors.Is(err, ErrNotFound):
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such vehicle")
	case err != nil:
		return nil, s.internal("vehicle idle time before sleep not written", err)
	}
	v.IdleBeforeSleepMinutes = minutes
	out, err := s.vehicleOf(ctx, v)
	if err != nil {
		return nil, err
	}
	return respond(out), nil
}

// registerSleep registers the vehicle's sleep setting.
func (s *Server) registerSleep(api huma.API) {
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "putVehicleSleep", Method: http.MethodPut, Path: "/vehicles/{vehicle}/sleep", Tags: []string{"vehicles"},
		Summary: "Set a vehicle's idle time before sleep",
		Description: "How long a Tesla stands parked and awake before Runsten stops reading its live data for a sleep " +
			"window, in whole minutes from 3 to 30. Raising it keeps short stops (such as a bakery or coffee stop) " +
			"out of the sleep window, at the cost of keeping the car awake slightly longer at every stop. null resets " +
			"it to the default (3 minutes).",
		Middlewares: huma.Middlewares{s.requireJSON},
	}, "The vehicle, with its sleep setting.", writeErrors(map[int]string{
		http.StatusBadRequest: errBody + " Also: `idle_before_sleep_minutes` outside 3 to 30.",
		http.StatusNotFound:   errVehicle,
		http.StatusConflict:   "`not_tesla`: only a Tesla has a sleep window.",
	})), s.putSleep)
}
