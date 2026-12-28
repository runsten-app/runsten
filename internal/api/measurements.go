package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/auth"
	"runsten/internal/core"
)

// Measurements stores completed charger sessions independently of derivation.
type Measurements interface {
	Installations(context.Context, string) ([]ChargerInstallation, error)
	ChangeInstallation(context.Context, string, InstallationChange) (string, error)
	PairInstallation(context.Context, string, string, string, string, string, string) error
	PutChargerPower(context.Context, string, string, time.Time, PowerReport) error
	ChargerPower(context.Context, string, string, string, time.Time) (*ChargerPower, error)
	EditMeasurement(context.Context, string, string, EventRef, MeasurementEdit) error
	MeasurementSources(context.Context, string, time.Time) ([]MeasurementSource, error)
	UnassignedMeasurements(context.Context, string, time.Time, string) ([]UnassignedMeasurement, string, error)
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
		Periods    []core.DeliveryPeriod `json:"periods,omitempty" nullable:"false" minItems:"1" maxItems:"512" doc:"Ordered non-overlapping metered periods within this session, summing to kwh."`
		Supply     *supplyInput          `json:"supply,omitempty"`
		Charger    string                `json:"charger" minLength:"1" maxLength:"128" pattern:"^[A-Za-z0-9_-]+$"`
		Place      string                `json:"place" format:"uuid"`
		Vehicle    *string               `json:"vehicle" format:"uuid" nullable:"true" doc:"Pass null when unknown."`
		Start      time.Time             `json:"started_at"`
		End        time.Time             `json:"ended_at"`
		KWh        float64               `json:"kwh" minimum:"0" doc:"Energy delivered by the charger during this session."`
		Resolution float64               `json:"resolution_kwh" exclusiveMinimum:"0"`
		Coverage   string                `json:"coverage" enum:"complete,partial,unknown"`
		Method     string                `json:"method" enum:"session,counter_delta" doc:"A session total or the difference of counter readings for this session."`
	}
}

func (s *Server) putMeasurement(ctx context.Context, in *measurementInput) (*struct{}, error) {
	b := in.Body
	m := core.ChargingMeasurement{
		MeasurementKey: in.key(), Charger: b.Charger, PlaceID: b.Place,
		Start: b.Start.UTC().Truncate(time.Microsecond), End: b.End.UTC().Truncate(time.Microsecond),
		KWh: b.KWh, ResolutionKWh: b.Resolution, Coverage: b.Coverage, Method: b.Method,
	}
	if b.Periods != nil {
		m.Periods = b.Periods
		for i, p := range m.Periods {
			m.Periods[i].Start = p.Start.UTC().Truncate(time.Microsecond)
			m.Periods[i].End = p.End.UTC().Truncate(time.Microsecond)
		}
		if !m.ValidPeriods() {
			return nil, invalidBody("periods", "invalid delivery period bounds or energy total")
		}
	}
	if b.Supply != nil {
		m.Supply = b.Supply.observation()
		if !m.Supply.ValidFor(m) {
			return nil, invalidBody("supply", "invalid currency, interval bounds or energy total")
		}
	}
	if !m.Start.Before(m.End) {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "ended_at must follow started_at at microsecond precision")
	}
	if b.Vehicle != nil {
		v, err := s.accountVehicle(ctx, *b.Vehicle)
		var problem *errorJSON
		if errors.As(err, &problem) && problem.Detail.Code == codeNotFound {
			return nil, rejectedMeasurement()
		}
		if err != nil {
			return nil, err
		}
		m.VehicleID = v.ID
	}
	if err := s.Measurements.PutMeasurement(ctx, sessionFrom(ctx).AccountID, m); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, rejectedMeasurement()
		}
		return nil, s.internal("measurement not saved", err)
	}
	return &struct{}{}, nil
}

func rejectedMeasurement() *errorJSON {
	return apiError(http.StatusNotFound, codeChargerRejected, "unknown installation, place or vehicle")
}

func (s *Server) deleteMeasurement(ctx context.Context, in *MeasurementPath) (*struct{}, error) {
	if err := s.Measurements.DeleteMeasurement(ctx, sessionFrom(ctx).AccountID, in.key()); err != nil {
		return nil, s.costError("measurement not withdrawn", "unknown installation", err)
	}
	return &struct{}{}, nil
}

func (s *Server) registerMeasurements(api huma.API) {
	s.registerInstallations(api)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "editChargeMeasurement", Method: http.MethodPost, Path: "/vehicles/{vehicle}/charges/{id}/measurements", Tags: []string{"charges"},
		Summary: "Edit a manual charger total or choose a measurement", DefaultStatus: http.StatusNoContent, Middlewares: huma.Middlewares{s.requireJSON},
	}, "Updated.", writeErrors(map[int]string{http.StatusNotFound: errEvent + " Or the candidate or window is no longer available."})), s.editMeasurement)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "unassignedMeasurements", Method: http.MethodGet, Path: "/charging-measurements/unassigned", Tags: []string{"charges"},
		Summary: "List charger sessions without a selected charge",
	}, "Unassigned sessions.", map[int]string{http.StatusBadRequest: errParameter, http.StatusUnauthorized: errUnauthorized, http.StatusInternalServerError: errInternal}), s.unassigned)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "measurementSources", Method: http.MethodGet, Path: "/charging-measurements/sources", Tags: []string{"charges"},
		Summary: "List charger paths observed in the available history",
	}, "Reporting paths.", map[int]string{http.StatusUnauthorized: errUnauthorized, http.StatusInternalServerError: errInternal}), s.measurementSources)
	huma.Register(api, s.scopedOperation(huma.Operation{
		OperationID: "putChargerPower", Method: http.MethodPut, Path: "/charger-installations/{source}/{instance}/power", Tags: []string{"charges"},
		Summary: "Report instantaneous charger power for an open charge", DefaultStatus: http.StatusNoContent, Middlewares: huma.Middlewares{s.requireJSON},
	}, auth.ScopeMeasurements, "Recorded or superseded.", writeErrors(map[int]string{http.StatusNotFound: "No matching open charge, or `charger_rejected` for an invalid pairing."})), s.putChargerPower)
	const path = "/charging-measurements/{source}/{instance}/{key}"
	huma.Register(api, s.scopedOperation(huma.Operation{
		OperationID: "putChargingMeasurement", Method: http.MethodPut, Path: path, Tags: []string{"charges"},
		Summary: "Record or correct a completed charger session", Description: "Replaces the entire observation at this key. It may precede the charge. Never creates a charge. A selected session updates tariff estimates.",
		DefaultStatus: http.StatusNoContent, Middlewares: huma.Middlewares{s.requireJSON},
	}, auth.ScopeMeasurements, "Recorded.", writeErrors(map[int]string{http.StatusNotFound: "`charger_rejected`: unknown installation, place or vehicle."})), s.putMeasurement)
	huma.Register(api, s.scopedOperation(huma.Operation{
		OperationID: "deleteChargingMeasurement", Method: http.MethodDelete, Path: path, Tags: []string{"charges"},
		Summary: "Withdraw a charger session", DefaultStatus: http.StatusNoContent,
	}, auth.ScopeMeasurements, "Withdrawn or already absent.", map[int]string{
		http.StatusNotFound: "Unknown installation.", http.StatusBadRequest: errBody, http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errCrossOrigin, http.StatusInternalServerError: errInternal,
	}), s.deleteMeasurement)
}

// MeasurementEdit includes the window and place shown to the driver.
type MeasurementEdit struct {
	Action     string    `json:"action" enum:"save,remove,choose,confirm,undo"`
	Start      time.Time `json:"started_after"`
	End        time.Time `json:"ended_before"`
	Place      string    `json:"place" doc:"Place ID or the empty string outside saved places."`
	ID         string    `json:"id" doc:"Candidate ID, empty for save."`
	KWh        *float64  `json:"kwh" nullable:"true" minimum:"0"`
	Resolution *float64  `json:"resolution_kwh" nullable:"true" exclusiveMinimum:"0"`
}

type editMeasurementInput struct {
	Vehicle string `path:"vehicle"`
	ID      string `path:"id"`
	Body    MeasurementEdit
}

func (s *Server) editMeasurement(ctx context.Context, in *editMeasurementInput) (*struct{}, error) {
	b := in.Body
	if b.Action == "save" {
		if b.KWh == nil || b.Resolution == nil || b.ID != "" {
			return nil, apiError(http.StatusBadRequest, codeInvalidBody, "save requires kwh, resolution_kwh and an empty id")
		}
	} else if !uuidPattern.MatchString(b.ID) || b.KWh != nil || b.Resolution != nil {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "expected a candidate id and null kwh and resolution_kwh")
	}
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	ref, err := s.chargeRef(ctx, v, in.ID)
	if err != nil {
		return nil, err
	}
	if err = s.Measurements.EditMeasurement(ctx, sessionFrom(ctx).AccountID, v.ID, ref, b); err != nil {
		return nil, s.costError("measurement edit failed", "charge or candidate no longer available", err)
	}
	return &struct{}{}, nil
}

type measurementOptionJSON struct {
	Origin     measurementJSON `json:"origin"`
	ID         string          `json:"id" format:"uuid"`
	KWh        float64         `json:"kwh"`
	Selectable bool            `json:"selectable"`
	Confirm    bool            `json:"confirmation_required"`
	Chosen     bool            `json:"chosen"`
}

func optionOf(o core.MeasurementOption) measurementOptionJSON {
	m := o.Reading
	return measurementOptionJSON{Origin: originOf(m), ID: m.ID, KWh: m.KWh, Selectable: o.Selectable, Confirm: o.Confirm, Chosen: o.Chosen}
}

// MeasurementSource describes one observed reporting path without installation identifiers.
type MeasurementSource struct {
	Place           string     `json:"place"`
	PlaceID         string     `json:"place_id"`
	Number          int        `json:"number" doc:"Charger number within this place and response only."`
	Charger         string     `json:"charger" enum:"Zappi,Wallbox,other"`
	Via             string     `json:"via" enum:"Home Assistant,evcc,other"`
	Vehicle         string     `json:"vehicle" doc:"Vehicle on the last session if specified."`
	FirstObservedAt time.Time  `json:"first_observed_at" doc:"Earliest session start within visible history, clipped to its lower bound. This does not indicate installation."`
	End             time.Time  `json:"ended_at" doc:"Latest visible session end, independent of retirement."`
	Received        *time.Time `json:"received_at" nullable:"true" doc:"Last changed session received, unknown for older readings."`
	Coverage        string     `json:"coverage" enum:"complete,partial,unknown"`
}
type measurementSourcesJSON struct {
	Items []MeasurementSource `json:"items" nullable:"false"`
}

func (s *Server) measurementSources(ctx context.Context, _ *struct{}) (*body[measurementSourcesJSON], error) {
	account := sessionFrom(ctx).AccountID
	limits, err := s.limitsOf(ctx, account)
	if err != nil {
		return nil, err
	}
	items, err := s.Measurements.MeasurementSources(ctx, account, limits.HistoryFrom)
	if err != nil {
		return nil, s.internal("reading measurement sources", err)
	}
	return respond(measurementSourcesJSON{Items: append([]MeasurementSource{}, items...)}), nil
}

// MeasurementTarget links a candidate to a charge where it can be chosen.
type MeasurementTarget struct {
	Vehicle string `json:"vehicle"`
	Charge  string `json:"charge"`
}

// UnassignedMeasurement includes all eligible charges for an unused session.
type UnassignedMeasurement struct {
	Reading core.ChargingMeasurement
	Targets []MeasurementTarget
}
type unassignedInput struct {
	Cursor string `query:"cursor" format:"uuid"`
}

// MeasurementOptionJSON exposes the embedded fields to the schema generator.
type MeasurementOptionJSON = measurementOptionJSON

type unassignedItemJSON struct {
	MeasurementOptionJSON
	Targets []MeasurementTarget `json:"targets" nullable:"false" doc:"Charges where an unassigned reading may be selected."`
}
type unassignedJSON struct {
	Items []unassignedItemJSON `json:"items" nullable:"false"`
	Next  string               `json:"next" doc:"Pass as cursor, even for an empty batch. Empty at the end."`
}

func (s *Server) unassigned(ctx context.Context, in *unassignedInput) (*body[unassignedJSON], error) {
	account := sessionFrom(ctx).AccountID
	limits, err := s.limitsOf(ctx, account)
	if err != nil {
		return nil, err
	}
	ms, next, err := s.Measurements.UnassignedMeasurements(ctx, account, limits.HistoryFrom, in.Cursor)
	if err != nil {
		return nil, s.internal("reading unassigned measurements", err)
	}
	out := unassignedJSON{Items: make([]unassignedItemJSON, 0, len(ms)), Next: next}
	for i := range ms {
		item := optionOf(core.MeasurementOption{Reading: &ms[i].Reading})
		out.Items = append(out.Items, unassignedItemJSON{item, append([]MeasurementTarget{}, ms[i].Targets...)})
	}
	return respond(out), nil
}

// LiveSupply estimates the portion of the charging load supplied by solar.
// The remainder is grid power. No household meter value is stored.
type LiveSupply struct {
	At     time.Time `json:"sampled_at" doc:"Oldest of the aligned charger and grid readings."`
	SolarW float64   `json:"solar_w" minimum:"0" maximum:"1000000" doc:"Estimated solar watts allocated to the charger."`
}

// ChargerPower is a timestamped instantaneous charger reading, never a session total.
type ChargerPower struct {
	At     time.Time
	Watts  float64
	Supply *LiveSupply
}

// PowerReport binds a single sample to the paired installation and inferred place.
type PowerReport struct {
	ChargerPower
	Source, Instance, Place string
}
type chargerPowerInput struct {
	Source   string `path:"source" pattern:"^[A-Za-z0-9_-]{1,64}$"`
	Instance string `path:"instance" format:"uuid"`
	Body     struct {
		Vehicle string      `json:"vehicle" format:"uuid"`
		At      time.Time   `json:"sampled_at"`
		Watts   float64     `json:"power_w" minimum:"0" maximum:"1000000"`
		Supply  *LiveSupply `json:"supply,omitempty"`
	}
}

// ErrChargeElsewhere means the pairing remains valid but the vehicle is elsewhere.
var ErrChargeElsewhere = errors.New("charge outside installation place")

func (s *Server) putChargerPower(ctx context.Context, in *chargerPowerInput) (*struct{}, error) {
	acc := sessionFrom(ctx).AccountID
	if MeasurementWriter(ctx) == "" {
		return nil, apiError(http.StatusForbidden, codeInsufficientScope, "a measurement token is required")
	}
	p := ChargerPower{At: in.Body.At, Watts: in.Body.Watts, Supply: in.Body.Supply}
	now := s.Clock.Now()
	if p.At.After(now) || !p.At.After(now.Add(-90*time.Second)) {
		return nil, invalidBody("sampled_at", "expected a current reading")
	}
	if split := p.Supply; split != nil {
		if split.SolarW > p.Watts || p.Watts == 0 || split.At.After(p.At) || p.At.Sub(split.At) > 10*time.Second {
			return nil, invalidBody("supply", "expected an aligned estimate within charger power")
		}
		if !split.At.After(now.Add(-90 * time.Second)) {
			p.Supply = nil
		}
	}
	v, err := s.accountVehicle(ctx, in.Body.Vehicle)
	if err != nil {
		return nil, err
	}
	limits, err := s.limitsOf(ctx, acc)
	if err != nil {
		return nil, err
	}
	missing := apiError(http.StatusNotFound, codeNotFound, "no matching open charge")
	if slices.Contains(limits.UnreadVehicles, v.ID) {
		return nil, missing
	}
	open, err := s.Charging.InProgress(ctx, acc, v.ID, s.netCapacity(v))
	if err != nil {
		return nil, s.internal("charge in progress not read", err)
	}
	if !open.OK || p.At.Before(open.V.DetectedAt) {
		return nil, missing
	}
	places, err := s.Settings.Places(ctx, acc)
	if err != nil {
		return nil, s.internal("places not read", err)
	}
	place, _ := core.PlaceOf(open.V.Charge, places)
	if place.ID == "" {
		return nil, missing
	}
	report := PowerReport{p, in.Source, in.Instance, place.ID}
	if err := s.Measurements.PutChargerPower(ctx, acc, v.ID, open.V.DetectedAt, report); err != nil {
		if errors.Is(err, ErrChargeElsewhere) {
			return nil, missing
		}
		if errors.Is(err, ErrNotFound) {
			return nil, rejectedMeasurement()
		}
		return nil, s.internal("charger power not saved", err)
	}
	return &struct{}{}, nil
}
