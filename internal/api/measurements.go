package api

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/auth"
	"runsten/internal/core"
)

// Measurements stores completed charger sessions independently of derivation.
type Measurements interface {
	PutMeasurement(context.Context, string, core.ChargingMeasurement) error
	DeleteMeasurement(context.Context, string, core.MeasurementKey) error
}

// MeasurementPath identifies a session for both replacement and withdrawal.
type MeasurementPath struct {
	Source   string `path:"source" pattern:"^[A-Za-z0-9_-]{1,64}$" doc:"The reporting integration."`
	Instance string `path:"instance" pattern:"^[A-Za-z0-9_-]{1,128}$" doc:"Stable identifier of its installation."`
	Key      string `path:"key" pattern:"^[A-Za-z0-9_-]{1,200}$" doc:"Stable identifier of this session within the installation."`
}

func (p MeasurementPath) key() core.MeasurementKey {
	return core.MeasurementKey{Source: p.Source, Instance: p.Instance, ExternalKey: p.Key}
}

type measurementInput struct {
	MeasurementPath
	Body struct {
		Charger    string    `json:"charger" minLength:"1" maxLength:"128" pattern:"^[A-Za-z0-9_-]+$"`
		Place      string    `json:"place" format:"uuid"`
		Vehicle    *string   `json:"vehicle" format:"uuid" nullable:"true" doc:"Pass null when unknown."`
		Start      time.Time `json:"started_at"`
		End        time.Time `json:"ended_at"`
		KWh        float64   `json:"kwh" minimum:"0" doc:"Energy delivered by the charger during this session."`
		Resolution float64   `json:"resolution_kwh" exclusiveMinimum:"0"`
		Coverage   string    `json:"coverage" enum:"complete,partial,unknown"`
		Method     string    `json:"method" enum:"session,counter_delta" doc:"A session total or the difference of counter readings for this session."`
	}
}

func (s *Server) putMeasurement(ctx context.Context, in *measurementInput) (*struct{}, error) {
	b := in.Body
	m := core.ChargingMeasurement{
		MeasurementKey: in.key(), Charger: b.Charger, PlaceID: b.Place,
		Start: b.Start.UTC().Truncate(time.Microsecond), End: b.End.UTC().Truncate(time.Microsecond),
		KWh: b.KWh, ResolutionKWh: b.Resolution, Coverage: b.Coverage, Method: b.Method,
	}
	if !m.Start.Before(m.End) {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "ended_at must follow started_at at microsecond precision")
	}
	if b.Vehicle != nil {
		v, err := s.accountVehicle(ctx, *b.Vehicle)
		if err != nil {
			return nil, err
		}
		m.VehicleID = v.ID
	}
	if err := s.Measurements.PutMeasurement(ctx, sessionFrom(ctx).AccountID, m); err != nil {
		return nil, s.costError("measurement not saved", "no such place or vehicle", err)
	}
	return &struct{}{}, nil
}

func (s *Server) deleteMeasurement(ctx context.Context, in *MeasurementPath) (*struct{}, error) {
	if err := s.Measurements.DeleteMeasurement(ctx, sessionFrom(ctx).AccountID, in.key()); err != nil {
		return nil, s.internal("measurement not withdrawn", err)
	}
	return &struct{}{}, nil
}

func (s *Server) registerMeasurements(api huma.API) {
	const path = "/charging-measurements/{source}/{instance}/{key}"
	huma.Register(api, s.scopedOperation(huma.Operation{
		OperationID: "putChargingMeasurement", Method: http.MethodPut, Path: path, Tags: []string{"charges"},
		Summary: "Record or correct a completed charger session", Description: "Replaces the entire observation at this key. It may precede the charge. Never creates a charge or changes billing.",
		DefaultStatus: http.StatusNoContent, Middlewares: huma.Middlewares{s.requireJSON},
	}, auth.ScopeMeasurements, "Recorded.", writeErrors(map[int]string{http.StatusNotFound: "No such place or vehicle in this account."})), s.putMeasurement)
	huma.Register(api, s.scopedOperation(huma.Operation{
		OperationID: "deleteChargingMeasurement", Method: http.MethodDelete, Path: path, Tags: []string{"charges"},
		Summary: "Withdraw a charger session", DefaultStatus: http.StatusNoContent,
	}, auth.ScopeMeasurements, "Withdrawn or already absent.", map[int]string{
		http.StatusBadRequest: errBody, http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errCrossOrigin, http.StatusInternalServerError: errInternal,
	}), s.deleteMeasurement)
}
