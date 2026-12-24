package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// VehicleCapacity stores the owner's comparison value independently of the model.
type VehicleCapacity interface {
	SetCapacityWhenNew(ctx context.Context, accountID, vehicleID string, kwh *float64) error
}

type capacitySettingJSON struct {
	KWh *float64 `json:"capacity_when_new_kwh" exclusiveMinimum:"0" doc:"Usable battery capacity when new in kWh. Send null to restore the automatic reference."`
}

type capacitySettingInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	Body    capacitySettingJSON
}

func (s *Server) putCapacityWhenNew(ctx context.Context, in *capacitySettingInput) (*body[vehicleJSON], error) {
	kwh := in.Body.KWh
	if kwh != nil && *kwh <= 0 {
		return nil, invalidBody("capacity_when_new_kwh", "must be positive")
	}
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	// Resolve details and pictures before committing so a failed read leaves the setting intact.
	v.CapacityWhenNewKWh = kwh
	out, err := s.vehicleOf(ctx, v)
	if err != nil {
		return nil, err
	}
	switch err := s.Capacities.SetCapacityWhenNew(ctx, sessionFrom(ctx).AccountID, v.ID, kwh); {
	case errors.Is(err, ErrNotFound):
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such vehicle")
	case err != nil:
		return nil, s.internal("capacity when new not written", err)
	}
	return respond(out), nil
}

func (s *Server) registerCapacityWhenNew(api huma.API) {
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "putCapacityWhenNew", Method: http.MethodPut, Path: "/vehicles/{vehicle}/capacity-when-new", Tags: []string{"vehicles"},
		Summary:     "Set the usable battery capacity when new",
		Description: "Only changes the comparison on the battery page. Energy, cycle counts and estimate filtering still use the automatic reference.",
		Middlewares: huma.Middlewares{s.requireJSON},
	}, "The vehicle with its updated capacity setting.", writeErrors(map[int]string{
		http.StatusBadRequest: errBody, http.StatusNotFound: errVehicle,
	})), s.putCapacityWhenNew)
}
