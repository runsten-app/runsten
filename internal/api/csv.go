package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
)

// The trips and charges of a period as CSV files, for a spreadsheet: the items of the
// lists, flattened, one row per event. RFC 4180, UTF-8, a header row named after the
// JSON fields, oldest first; times in RFC 3339 UTC, numbers with a decimal point, an
// unknown value an empty cell. The whole period is read at once, from one snapshot.

// csvInput is the period of a CSV file.
type csvInput struct {
	Vehicle string    `path:"vehicle" doc:"The vehicle ID."`
	From    time.Time `query:"from" doc:"Keeps the events that may have happened, at least partly, at or after this time, as the lists do." example:"2026-09-01T00:00:00Z"`
	To      time.Time `query:"to" doc:"Keeps the events that may have happened, at least partly, before this time. With from, it must come after from." example:"2026-10-01T00:00:00Z"`
}

// tripsCSVInput is csvInput with the purpose of the trips.
type tripsCSVInput struct {
	Vehicle string            `path:"vehicle" doc:"The vehicle ID."`
	From    time.Time         `query:"from" doc:"Keeps the events that may have happened, at least partly, at or after this time, as the lists do." example:"2026-09-01T00:00:00Z"`
	To      time.Time         `query:"to" doc:"Keeps the events that may have happened, at least partly, before this time. With from, it must come after from." example:"2026-10-01T00:00:00Z"`
	Purpose purposeFilterJSON `query:"purpose" doc:"Keeps the trips of this purpose, as the list does with the same parameter; none keeps those without one." example:"business"`
}

// chargesCSVInput is csvInput with the place of the charges.
type chargesCSVInput struct {
	Vehicle string    `path:"vehicle" doc:"The vehicle ID."`
	From    time.Time `query:"from" doc:"Keeps the events that may have happened, at least partly, at or after this time, as the lists do." example:"2026-09-01T00:00:00Z"`
	To      time.Time `query:"to" doc:"Keeps the events that may have happened, at least partly, before this time. With from, it must come after from." example:"2026-10-01T00:00:00Z"`
	ChargeFilters
}

type csvOutput struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	Body               []byte
}

// csvEvents reads every event of the period, as the lists filter them, the account's
// limits applied, newest first.
func csvEvents[E any](ctx context.Context, s *Server, in *csvInput,
	read func(accountID string, v Vehicle, q EventQuery) ([]E, error),
) ([]E, AccountLimits, error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, AccountLimits{}, err
	}
	q, err := eventQuery(&listInput{From: in.From, To: in.To})
	if err != nil {
		return nil, AccountLimits{}, err
	}
	l, err := s.limitsOf(ctx, sessionFrom(ctx).AccountID)
	if err != nil {
		return nil, AccountLimits{}, err
	}
	if l.HistoryFrom.After(q.From) {
		q.From = l.HistoryFrom
		if !q.To.IsZero() && !q.From.Before(q.To) {
			return nil, l, nil
		}
	}
	events, err := read(sessionFrom(ctx).AccountID, v, q)
	if err != nil {
		return nil, l, s.internal("events not read", err)
	}
	return events, l, nil
}

// csvFile writes the rows, oldest first, after the header, as an attachment named
// after the kind and the day.
func (s *Server) csvFile(kind string, header []string, rows [][]string) (*csvOutput, error) {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.UseCRLF = true
	_ = w.Write(header) // into a buffer: never fails
	for _, r := range slices.Backward(rows) {
		_ = w.Write(r)
	}
	w.Flush()
	return &csvOutput{
		ContentType: "text/csv; charset=utf-8",
		ContentDisposition: `attachment; filename="runsten-` + kind + `-` +
			s.Clock.Now().UTC().Format(time.DateOnly) + `.csv"`,
		Body: b.Bytes(),
	}, nil
}

var tripsHeader = []string{
	"id", "reconstructed", "start_after", "start_before", "end_after", "end_before",
	"distance_km", "start_odometer_km", "end_odometer_km", "start_soc_pct", "end_soc_pct",
	"start_range_km", "end_range_km", "energy_kwh", "capacity_kwh", "capacity_source",
	"start_lat", "start_lon", "start_place", "start_address", "end_lat", "end_lon", "end_place", "end_address",
	"outside_temp_c", "vehicle_trip_meter_km", "vehicle_consumption_kwh_per_100km", "imported", "sources",
	"cost_currency", "cost_min", "cost_max", "cost_per_100km_min", "cost_per_100km_max", "cost_price_per_kwh_min",
	"cost_price_per_kwh_max", "cost_charges", "purpose", "purpose_origin",
}

func (s *Server) tripsCSV(ctx context.Context, in *tripsCSVInput) (*csvOutput, error) {
	var places []core.Place
	var vehicle Vehicle
	trips, l, err := csvEvents(ctx, s, &csvInput{Vehicle: in.Vehicle, From: in.From, To: in.To}, func(acc string, v Vehicle, q EventQuery) ([]core.Trip, error) {
		var err error
		if places, err = s.Settings.Places(ctx, acc); err != nil {
			return nil, err //nolint:wrapcheck // logged by csvEvents, never shown
		}
		vehicle = v
		return s.Reader.ListTrips(ctx, acc, v.ID, q)
	})
	if err != nil {
		return nil, err
	}
	purposes, err := s.tripPurposes(ctx, vehicle.ID, trips, places)
	if err != nil {
		return nil, s.internal("trip purposes not read", err)
	}
	kept, ps := trips[:0:0], purposes[:0:0]
	for i, t := range trips {
		if in.Purpose.matches(purposes[i]) {
			kept, ps = append(kept, t), append(ps, purposes[i])
		}
	}
	trips = kept
	costs, err := s.tripCosts(ctx, vehicle, trips, l)
	if err != nil {
		return nil, s.internal("trip costs not read", err)
	}
	book := s.addresses(ctx, places, tripPositions(trips...)...)
	rows := make([][]string, len(trips))
	for i, t := range trips {
		if costs[i].OK && costs[i].V.Price.Incomplete {
			return nil, s.internal("trip export incomplete", errors.New("charger readings unavailable"))
		}
		j := tripOf(t, places, book, costs[i], ps[i])
		rows[i] = slices.Concat(eventCells(j.EventFields), []string{
			num(j.DistanceKm), num(j.StartOdometerKm), num(j.EndOdometerKm), num(j.StartSoCPct), num(j.EndSoCPct),
			num(j.StartRangeKm), num(j.EndRangeKm), num(j.EnergyKWh),
		}, capacityCells(j.CapacityFields),
			positionCells(j.StartPosition, j.StartPlace, j.StartAddress),
			positionCells(j.EndPosition, j.EndPlace, j.EndAddress),
			[]string{num(j.OutsideTempC), num(j.VehicleReported.TripMeterKm), num(j.VehicleReported.ConsumptionKWhPer100km)},
			provenanceCells(j.EventFields), tripCostCells(j.Cost), purposeCells(j.TripPurposeFields))
	}
	return s.csvFile("trips", tripsHeader, rows)
}

var chargesHeader = []string{
	"id", "reconstructed", "start_after", "start_before", "end_after", "end_before",
	"type", "start_soc_pct", "end_soc_pct", "target_soc_pct", "energy_soc_kwh", "energy_power_kwh",
	"energy_measured_kwh", "energy_grid_kwh", "capacity_kwh", "capacity_source", "lat", "lon", "place", "address",
	"cost_currency", "cost_min", "cost_max", "cost_source", "cost_energy_kwh", "cost_efficiency", "cost_note",
	"average_power_kw", "max_current_a", "phases", "outside_temp_c", "imported", "sources", "place_origin", "charger_kwh", "energy_source",
}

func (s *Server) chargesCSV(ctx context.Context, in *chargesCSVInput) (*csvOutput, error) {
	var priced PricedCharges
	var charger core.Value[float64]
	period := &csvInput{Vehicle: in.Vehicle, From: in.From, To: in.To}
	charges, l, err := csvEvents(ctx, s, period, func(acc string, v Vehicle, q EventQuery) ([]core.Charge, error) {
		var err error
		if charger, err = s.chargerOf(ctx, v); err != nil {
			return nil, err
		}
		q.Place = in.chargesAt()
		priced, err = s.Reader.ListCharges(ctx, acc, v.ID, q)
		return priced.Charges, err //nolint:wrapcheck // logged by csvEvents, never shown
	})
	if err != nil {
		return nil, err
	}
	rows := make([][]string, len(charges))
	pr := s.pricing(priced, charger)
	for i, j := range s.chargesOf(ctx, priced, charger, l) {
		if !l.NoCosts && charges[i].Measurement.Reason == "unavailable" &&
			((j.Cost.ok && j.Cost.v.Source == costSourceJSON(core.CostTariff)) || (!j.Cost.ok && pr.HasTariff(charges[i]))) {
			return nil, s.internal("charge export incomplete", errors.New("charger readings unavailable"))
		}
		kwh, source, _ := statementEnergy(pr, charges[i])
		typ := ""
		if j.Type.ok {
			typ = string(j.Type.v)
		}
		rows[i] = slices.Concat(eventCells(j.EventFields), []string{
			typ, num(j.StartSoCPct), num(j.EndSoCPct), num(j.TargetSoCPct), num(j.EnergySoCKWh), num(j.EnergyPowerKWh),
			num(j.EnergyMeasuredKWh), num(j.EnergyGridKWh),
		}, capacityCells(j.CapacityFields), positionCells(j.Position, j.Place, j.Address),
			costCells(j.Cost, priced.Currency.V.MinorDigits),
			[]string{num(j.AveragePowerKW), num(j.MaxCurrentA), count(j.Phases), num(j.OutsideTempC)}, provenanceCells(j.EventFields),
			[]string{string(j.PlaceOrigin.v), num(kwh), string(source.v)})
	}
	return s.csvFile("charges", chargesHeader, rows)
}

func eventCells(e EventFields) []string {
	return []string{
		e.ID, strconv.FormatBool(e.Reconstructed),
		instant(e.Start.After), instant(e.Start.Before), instant(e.End.After), instant(e.End.Before),
	}
}

// provenanceCells come last: the columns added after the others, which a spreadsheet
// reading the file by position still finds where they were.
func provenanceCells(e EventFields) []string {
	return []string{strconv.FormatBool(e.Imported), strings.Join(e.Sources, " ")}
}

func capacityCells(c CapacityFields) []string {
	source := ""
	if c.CapacitySource.ok {
		source = string(c.CapacitySource.v)
	}
	return []string{num(c.CapacityKWh), source}
}

func positionCells(pos null[positionJSON], place null[placeRefJSON], address *string) []string {
	out := []string{"", "", "", textCell(address)}
	if pos.ok {
		out[0], out[1] = strconv.FormatFloat(pos.v.Lat, 'f', -1, 64), strconv.FormatFloat(pos.v.Lon, 'f', -1, 64)
	}
	if place.ok {
		out[2] = cell(place.v.Name)
	}
	return out
}

// costCells write the bounds in major units, with the currency's digits: what a
// spreadsheet sums.
func costCells(c null[costJSON], digits int) []string {
	if !c.ok {
		return make([]string, 7)
	}
	return []string{
		string(c.v.Currency), major(c.v.MinMinor, digits), major(c.v.MaxMinor, digits), string(c.v.Source),
		num(c.v.EnergyKWh), num(c.v.Efficiency), textCell(c.v.Note),
	}
}

// purposeCells write a trip's purpose and its origin.
func purposeCells(p TripPurposeFields) []string {
	return []string{string(p.Purpose.v), string(p.PurposeOrigin.v)}
}

// tripCostCells write a trip's cost as costCells, and the price per kWh as the API
// gives it; after the provenance, the columns that came last.
func tripCostCells(c null[tripCostJSON]) []string {
	if !c.ok {
		return make([]string, 8)
	}
	cur, _ := core.CurrencyOf(string(c.v.Currency))
	out := []string{
		string(c.v.Currency), major(c.v.MinMinor, cur.MinorDigits), major(c.v.MaxMinor, cur.MinorDigits), "", "",
		strconv.FormatFloat(c.v.Price.PricePerKWh.Min, 'f', -1, 64), strconv.FormatFloat(c.v.Price.PricePerKWh.Max, 'f', -1, 64),
		strconv.Itoa(c.v.Price.Charges),
	}
	if p := c.v.Per100km; p.ok {
		out[3], out[4] = major(p.v.MinMinor, cur.MinorDigits), major(p.v.MaxMinor, cur.MinorDigits)
	}
	return out
}

func instant(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func num(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

func count(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

func textCell(v *string) string {
	if v == nil {
		return ""
	}
	return cell(*v)
}

// cell keeps a text a spreadsheet would take for a formula a text: a place's name, an
// address or a note may begin with one of its signs (OWASP's CSV injection).
func cell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

// major writes an amount of minor units in major units: 524 cents, 5.24.
func major(minor int64, digits int) string {
	s := strconv.FormatInt(minor, 10)
	if digits == 0 {
		return s
	}
	if len(s) <= digits {
		s = strings.Repeat("0", digits-len(s)+1) + s
	}
	return s[:len(s)-digits] + "." + s[len(s)-digits:]
}

// registerCSV registers the CSV files of the trips and charges.
func (s *Server) registerCSV(api huma.API) {
	errs := map[int]string{
		http.StatusBadRequest:   "`invalid_parameter`: `from` or `to`; the message names the parameter.",
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errFeature, http.StatusNotFound: errVehicle,
		http.StatusInternalServerError: errInternal,
	}
	const description = "Every event of the period the list would give, as a CSV file (RFC 4180, UTF-8, a header row) " +
		"for a spreadsheet: oldest first, one row per event, its fields flattened and named after the JSON ones " +
		"(`start_after` is `start.after`). Times are RFC 3339 in UTC, numbers have a decimal point, an unknown value " +
		"is an empty cell, `sources` are separated by spaces. A text that would begin with `=`, `+`, `-` or `@` is " +
		"prefixed with `'`, so that no spreadsheet takes it for a formula."
	csvOperation(s, api, "tripsCSV", "trips", "The trips of a vehicle, as CSV", description+
		" A trip's cost is in major units of the currency (`cost_min`, `cost_max`, and for 100 km `cost_per_100km_min` and `cost_per_100km_max`), "+
		"its price per kWh as `price.price_per_kwh` (`cost_price_per_kwh_min` and `_max`), on `cost_charges` charges.", errs, s.tripsCSV)
	chargeErrs := maps.Clone(errs)
	chargeErrs[http.StatusBadRequest] = "`invalid_parameter`: `from`, `to` or `place`; the message names the parameter."
	csvOperation(s, api, "chargesCSV", "charges", "The charges of a vehicle, as CSV", description+
		" A charge's cost is in major units of the currency (`cost_min` and `cost_max`, 5.24 for 524 cents).", chargeErrs, s.chargesCSV)
}

// csvOperation registers the CSV file of a kind of event.
func csvOperation[I any](s *Server, api huma.API, id, kind, summary, description string, errs map[int]string,
	handler func(context.Context, *I) (*csvOutput, error),
) {
	o := s.operation(huma.Operation{
		OperationID: id, Method: http.MethodGet, Path: "/vehicles/{vehicle}/" + kind + ".csv", Tags: []string{"events"},
		Summary: summary, Description: description,
		Middlewares: huma.Middlewares{s.requireCSV},
	}, "The CSV file, as an attachment (Content-Disposition), named after the day.", errs)
	o.Responses["200"].Content = map[string]*huma.MediaType{
		"text/csv": {Schema: &huma.Schema{Type: huma.TypeString, Description: "The header row, then a row per event."}},
	}
	huma.Register(api, o, handler)
	// huma describes the output's headers itself, Content-Type among them, which
	// the content's media type already tells.
	api.OpenAPI().Paths[o.Path].Get.Responses["200"].Headers = map[string]*huma.Param{
		"Content-Disposition": {
			Description: "attachment, with a file name such as runsten-" + kind + "-2026-10-01.csv.", Required: true,
			Schema: &huma.Schema{Type: huma.TypeString},
		},
	}
}
