package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
)

// MeterReadings reads and writes the readings of the places' meters. Every method is
// restricted to the account: another account's place has none, and is not found.
type MeterReadings interface {
	// MeterReadings returns the readings of the place's meter, the oldest first.
	MeterReadings(ctx context.Context, accountID, placeID string) ([]core.MeterReading, error)
	// AddMeterReading returns the new reading's ID: ErrNotFound without such a place,
	// ErrMeterReadingTaken when the place has a reading at that time, and
	// ErrTooManyMeterReadings when it has MaxMeterReadings.
	AddMeterReading(ctx context.Context, accountID, placeID string, r core.MeterReading) (string, error)
	// DeleteMeterReading fails with ErrNotFound when the place has no such reading.
	DeleteMeterReading(ctx context.Context, accountID, placeID, readingID string) error
}

// MaxMeterReadings bounds the readings of a place's meter. A safety cap: a reading a
// month for eighty years.
const MaxMeterReadings = 1000

// maxMeterIndex bounds a meter's index, in kWh: the store keeps nine digits before the
// point.
const maxMeterIndex = 999_999_999

var (
	// ErrMeterReadingTaken is returned when the place's meter has a reading at that time already.
	ErrMeterReadingTaken = errors.New("the meter has a reading at that time")
	// ErrTooManyMeterReadings is returned when the place's meter has MaxMeterReadings already.
	ErrTooManyMeterReadings = errors.New("too many meter readings")
)

type meterReadingJSON struct {
	ID       string    `json:"id" format:"uuid"`
	ReadAt   time.Time `json:"read_at" pattern:"Z$" doc:"When the meter was read, to the second."`
	IndexKWh float64   `json:"index_kwh" minimum:"0" doc:"The meter's index, in kWh, to the thousandth."`
}

func meterReadingOf(r core.MeterReading) meterReadingJSON {
	return meterReadingJSON{ID: r.ID, ReadAt: r.At.UTC(), IndexKWh: r.IndexKWh}
}

type meterReadingListJSON struct {
	Items []meterReadingJSON `json:"items" nullable:"false" doc:"The readings, the oldest first."`
}

type meterReadingBody struct {
	Body struct {
		ReadAt   time.Time `json:"read_at" doc:"When the meter was read; kept to the second."`
		IndexKWh float64   `json:"index_kwh" minimum:"0" maximum:"999999999" doc:"The meter's index, in kWh; kept to the thousandth."`
	}
	Place string `path:"place" doc:"The place ID."`
}

type meterReadingCreated struct {
	Body meterReadingJSON
}

type meterReadingInput struct {
	Place   string `path:"place" doc:"The place ID."`
	Reading string `path:"reading" doc:"The reading's ID."`
}

// meterPlace checks the account has the place.
func (s *Server) meterPlace(ctx context.Context, id string) error {
	if s.Meters == nil {
		return errNoMeters()
	}
	if !uuidPattern.MatchString(id) {
		return apiError(http.StatusNotFound, codeNotFound, "no such place")
	}
	_, found, err := s.Settings.Place(ctx, sessionFrom(ctx).AccountID, strings.ToLower(id))
	switch {
	case err != nil:
		return s.internal("place not read", err)
	case !found:
		return apiError(http.StatusNotFound, codeNotFound, "no such place")
	}
	return nil
}

func (s *Server) listMeterReadings(ctx context.Context, in *placeInput) (*body[meterReadingListJSON], error) {
	if err := s.meterPlace(ctx, in.Place); err != nil {
		return nil, err
	}
	rs, err := s.Meters.MeterReadings(ctx, sessionFrom(ctx).AccountID, strings.ToLower(in.Place))
	if err != nil {
		return nil, s.internal("meter readings not read", err)
	}
	out := meterReadingListJSON{Items: make([]meterReadingJSON, 0, len(rs))}
	for _, r := range rs {
		out.Items = append(out.Items, meterReadingOf(r))
	}
	return respond(out), nil
}

func (s *Server) addMeterReading(ctx context.Context, in *meterReadingBody) (*meterReadingCreated, error) {
	if s.Meters == nil {
		return nil, errNoMeters()
	}
	if !uuidPattern.MatchString(in.Place) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such place")
	}
	if in.Body.IndexKWh > maxMeterIndex { // huma checks the bound: never
		return nil, invalidBody("index_kwh", "too large")
	}
	r := core.MeterReading{At: in.Body.ReadAt.UTC().Truncate(time.Second), IndexKWh: thousandths(in.Body.IndexKWh)}
	id, err := s.Meters.AddMeterReading(ctx, sessionFrom(ctx).AccountID, strings.ToLower(in.Place), r)
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such place")
	case errors.Is(err, ErrMeterReadingTaken):
		return nil, apiError(http.StatusConflict, codeReadingTaken, "the meter has a reading at that time already")
	case errors.Is(err, ErrTooManyMeterReadings):
		return nil, apiError(http.StatusConflict, codeTooManyReadings, fmt.Sprintf("the meter has %d readings already", MaxMeterReadings))
	case err != nil:
		return nil, s.internal("meter reading not added", err)
	}
	r.ID = id
	return &meterReadingCreated{Body: meterReadingOf(r)}, nil
}

func (s *Server) deleteMeterReading(ctx context.Context, in *meterReadingInput) (*struct{}, error) {
	if s.Meters == nil {
		return nil, errNoMeters()
	}
	if !uuidPattern.MatchString(in.Place) || !uuidPattern.MatchString(in.Reading) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such reading")
	}
	err := s.Meters.DeleteMeterReading(ctx, sessionFrom(ctx).AccountID, strings.ToLower(in.Place), strings.ToLower(in.Reading))
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such reading")
	case err != nil:
		return nil, s.internal("meter reading not deleted", err)
	}
	return &struct{}{}, nil
}

// thousandths rounds to the thousandth of a kWh, as the store keeps an index.
func thousandths(x float64) float64 { return math.Round(x*1000) / 1000 }

// errNoMeters is the answer of an instance that keeps no readings (Config.Meters nil).
func errNoMeters() error {
	return apiError(http.StatusNotFound, codeNotFound, "this instance keeps no meter readings")
}

// registerMeterReadings registers the readings of the places' meters.
func (s *Server) registerMeterReadings(api huma.API) {
	const errPlace = "`not_found`: no such place in the account. Another account's place is not found either."
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "listMeterReadings", Method: http.MethodGet, Path: "/places/{place}/meter-readings", Tags: []string{"settings"},
		Summary: "The readings of a place's meter",
		Description: "The indexes of the place's meter (most often a MID-certified one: the home charger's, or a dedicated one) " +
			"that the user entered. The statement of the charges at the place states the energy of a period from the " +
			"readings closest to its bounds.",
	}, "The readings, the oldest first.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusNotFound: errPlace, http.StatusInternalServerError: errInternal,
	}), s.listMeterReadings)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "addMeterReading", Method: http.MethodPost, Path: "/places/{place}/meter-readings", Tags: []string{"settings"},
		Summary:       "Add a reading of a place's meter",
		Description:   fmt.Sprintf("At most %d readings per place, one at a time.", MaxMeterReadings),
		DefaultStatus: http.StatusCreated, Middlewares: huma.Middlewares{s.requireJSON},
	}, "The reading, with its ID.", writeErrors(map[int]string{
		http.StatusNotFound: errPlace,
		http.StatusConflict: "`reading_taken`: the meter has a reading at that time already. " +
			fmt.Sprintf("`too_many_readings`: the meter has %d readings already.", MaxMeterReadings),
	})), s.addMeterReading)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "deleteMeterReading", Method: http.MethodDelete, Path: "/places/{place}/meter-readings/{reading}", Tags: []string{"settings"},
		Summary: "Delete a reading of a place's meter", DefaultStatus: http.StatusNoContent,
	}, "Deleted.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errCrossOrigin,
		http.StatusNotFound:            "`not_found`: no such place in the account, or no such reading of its meter.",
		http.StatusInternalServerError: errInternal,
	}), s.deleteMeterReading)
}
