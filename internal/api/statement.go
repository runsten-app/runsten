package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
)

// maxStatementPeriod bounds a statement's period: a quarter, an hour of a change of
// time included, with a day to spare.
const maxStatementPeriod = 93 * 24 * time.Hour

type chargeStatementInput struct {
	Vehicle string    `path:"vehicle" doc:"The vehicle ID."`
	Place   string    `query:"place" required:"true" pattern:"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$" doc:"The place's ID: the charges whose place is this one, as the statistics' charges_by_place and the list's place parameter count them." example:"8d2f5a52-6f0c-4f0e-9a7b-3c1d2e4f5a6b"`
	From    time.Time `query:"from" required:"true" doc:"The start of the period [from, to): a month or a quarter, as the user's time zone starts it." example:"2026-09-01T00:00:00+02:00"`
	To      time.Time `query:"to" required:"true" doc:"The end of the period, excluded; it must come after from, at most 93 days after." example:"2026-10-01T00:00:00+02:00"`
}

type chargeStatementJSON struct {
	ReadingsUnavailable bool                     `json:"readings_unavailable" doc:"The charger lookup failed. Only the independent period meter can support a refund. Do not issue a session-only statement."`
	Place               placeRefJSON             `json:"place"`
	From                time.Time                `json:"from" pattern:"Z$" doc:"The start of the period: the requested one, or the start of the history the account sees when it is later."`
	To                  time.Time                `json:"to" pattern:"Z$"`
	Charges             []statementChargeJSON    `json:"charges" nullable:"false" doc:"The charges at the place that started in the period (start.before, the first instant each had certainly started, within [from, to)), oldest first: a charge across the end of a period is in the one it started in, never in both."`
	EnergyKWh           float64                  `json:"energy_kwh" minimum:"0" doc:"The sum of the charges' energy_kwh, as rounded: the total of the statement."`
	EnergyUnknown       int                      `json:"energy_unknown" minimum:"0" doc:"The charges whose energy is unknown, left out of energy_kwh."`
	Meter               null[statementMeterJSON] `json:"meter" doc:"The energy of the period from the place's meter: the readings closest to from and to, each at most 7 days away. null without two such readings, or on an instance that keeps none."`
}

// statementMeterJSON is the energy a place's meter gives a statement's period.
type statementMeterJSON struct {
	Start     meterReadingJSON `json:"start" doc:"The reading closest to the period's start."`
	End       meterReadingJSON `json:"end" doc:"The reading closest to the period's end."`
	EnergyKWh *float64         `json:"energy_kwh" minimum:"0" doc:"end's index less start's: the energy the meter counted between the two readings, every vehicle charged there included. What the refund is on, when the meter is the one the employer asks for. null when end's index is below start's: a meter replaced, or a reading mistyped."`
	GapKWh    *float64         `json:"gap_kwh" doc:"energy_kwh less the statement's energy_kwh, the charges': positive when the meter counted more (another vehicle charged at the place, a charge missed or of unknown energy, readings a few days off the period's bounds), negative when it counted less (an estimate's efficiency too low). null with energy_kwh or when charger readings could not be checked."`
}

type statementChargeJSON struct {
	EventFields
	Type      null[chargeTypeJSON]   `json:"type"`
	EnergyKWh *float64               `json:"energy_kwh" minimum:"0" doc:"Energy at the charger, losses included, to the hundredth of a kWh. Meter certification is unverified: the selected session total, else the energy the vehicle's maker recorded (energy_grid_kwh of the charge), else an estimate, the energy into the battery (energy_measured_kwh, else energy_soc_kwh, itself an estimate) over efficiency, as a tariff's cost estimates it. null when the charge has none."`
	Source    null[energySourceJSON] `json:"energy_source" doc:"charger: selected charger total. maker: energy_kwh is what the vehicle's maker recorded. estimate: it is estimated from the battery and the charging efficiency. null when energy_kwh is."`
	// Efficiency as the one of a tariff's cost.
	Efficiency *float64 `json:"efficiency" exclusiveMinimum:"0" maximum:"1" doc:"The assumed share of the energy drawn from the grid that reaches the battery, behind an estimate: the place's, or else the default of the settings for the charge's type. null for measurements and missing energy."`
}

type energySourceJSON string

const (
	energyCharger  energySourceJSON = "charger"
	energyMaker    energySourceJSON = "maker"
	energyEstimate energySourceJSON = "estimate"
)

// Schema lists the sources of a statement's energy.
func (energySourceJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(energyMaker, energyEstimate, energyCharger)
}

// getChargeStatement is the statement of a vehicle's charges at a place over a month or a
// quarter, for an employer's refund of the charging at home by the kWh. The place of each
// charge is the one the statistics and the list read, never worked out here again.
func (s *Server) getChargeStatement(ctx context.Context, in *chargeStatementInput) (*body[chargeStatementJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	from, to := in.From.UTC(), in.To.UTC()
	if !from.Before(to) {
		return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "from must be before to")
	}
	if to.Sub(from) > maxStatementPeriod {
		return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "to: at most 93 days after from")
	}
	acc := sessionFrom(ctx).AccountID
	id := strings.ToLower(in.Place)
	places, err := s.Settings.Places(ctx, acc)
	if err != nil {
		return nil, s.internal("places not read", err)
	}
	i := slices.IndexFunc(places, func(p core.Place) bool { return p.ID == id })
	if i < 0 {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such place")
	}
	// The charges the account's history hides are not stated either.
	l, err := s.limitsOf(ctx, acc)
	if err != nil {
		return nil, err
	}
	if l.HistoryFrom.After(from) {
		from = l.HistoryFrom.UTC()
	}
	if from.After(to) {
		from = to // a period wholly before the history stays empty, never reversed
	}
	out := chargeStatementJSON{Place: placeRefOf(places[i]), From: from, To: to, Charges: []statementChargeJSON{}}
	if !from.Before(to) {
		return respond(out), nil // nor a meter's energy: the period is hidden
	}
	q := EventQuery{From: from, To: to, Place: core.ChargesAt{Group: core.PlaceGroupPlace, PlaceID: id}}
	priced, err := s.Reader.ListCharges(ctx, acc, v.ID, q)
	if err != nil {
		return nil, s.internal("charges not read", err)
	}
	pr := s.pricing(priced, core.Value[float64]{})
	charges := priced.Charges
	slices.Reverse(charges) // oldest first
	var total float64

	for _, c := range charges {
		if d := c.Dated(); d.Before(from) || !d.Before(to) {
			continue // in the period it is dated in, where it started
		}
		row := statementChargeJSON{
			EventFields: eventOf(c.DetectedAt, c.Reconstructed, c.Start, c.End, c.Sources, c.Import),
			Type:        nullOf(c.Type, text[core.ChargeType, chargeTypeJSON]),
		}
		out.ReadingsUnavailable = out.ReadingsUnavailable || c.Measurement.Reason == "unavailable"
		row.EnergyKWh, row.Source, row.Efficiency = statementEnergy(pr, c)
		if row.EnergyKWh != nil {
			total += *row.EnergyKWh
		} else {
			out.EnergyUnknown++
		}
		out.Charges = append(out.Charges, row)
	}
	out.EnergyKWh = hundredths(total)
	if s.Meters != nil {
		readings, err := s.Meters.MeterReadings(ctx, acc, id)
		if err != nil {
			return nil, s.internal("meter readings not read", err)
		}
		out.Meter = statementMeter(readings, from, to, out.EnergyKWh)
	}
	if out.ReadingsUnavailable {
		if !out.Meter.ok || out.Meter.v.EnergyKWh == nil {
			return nil, s.internal("statement incomplete", errors.New("charger readings unavailable"))
		}
		out.Meter.v.GapKWh = nil
	}
	return respond(out), nil
}

// statementMeter is the meter's energy of the period [from, to), against the charges'.
func statementMeter(readings []core.MeterReading, from, to time.Time, charges float64) null[statementMeterJSON] {
	start, end, ok := core.MeterSpan(readings, from, to)
	if !ok {
		return null[statementMeterJSON]{}
	}
	m := statementMeterJSON{Start: meterReadingOf(start), End: meterReadingOf(end)}
	if d := thousandths(end.IndexKWh - start.IndexKWh); d >= 0 {
		// The gap from the energy as it reads: energy_kwh less energy_kwh of the charges,
		// to the hundredth, never a hundredth off.
		energy := hundredths(d)
		gap := hundredths(energy - charges)
		m.EnergyKWh, m.GapKWh = &energy, &gap
	}
	return null[statementMeterJSON]{v: m, ok: true}
}

func statementEnergy(pr core.Pricing, c core.Charge) (*float64, null[energySourceJSON], *float64) {
	if c.Measurement.Reason == "unavailable" {
		return nil, null[energySourceJSON]{}, nil
	}
	energy, eta := pr.GridEnergy(c)
	if !energy.OK {
		return nil, null[energySourceJSON]{}, nil
	}
	kwh := hundredths(energy.V)
	src := energyMaker
	if c.Measurement.Selected != nil || c.Measurement.AgreedKWh.OK {
		src = energyCharger
	} else if eta.OK {
		src = energyEstimate
	}
	return &kwh, known(src), opt(eta, same)
}

// hundredths rounds to the hundredth, as the statement prints its energies: its total is
// the sum of the lines as they read.
func hundredths(x float64) float64 { return math.Round(x*100) / 100 }

// registerChargeStatement registers the statement of the charges at a place.
func (s *Server) registerChargeStatement(api huma.API) {
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getChargeStatement", Method: http.MethodGet, Path: "/vehicles/{vehicle}/charge-statement",
		Tags: []string{"events"}, Summary: "The statement of the charges at a place over a period",
		Description: "The charges of a vehicle at one place over a month or a quarter, each with the energy at the " +
			"charger, and their total: what an employer refunds by the kWh for a company car charged at home. A charge's " +
			"energy has no verified meter certification: the selected charger total, then the maker's record, else an estimate " +
			"from the battery and the charging efficiency. The place's meter, when its readings were entered near the " +
			"period's bounds, gives the period's energy apart (meter), with its gap to the charges'. The price of the kWh " +
			"is the refund's, not the place's tariff: the client applies it.",
	}, "The statement.", map[int]string{
		http.StatusBadRequest:          "`invalid_parameter`: `place`, `from` or `to`; the message names the parameter.",
		http.StatusUnauthorized:        errUnauthorized,
		http.StatusNotFound:            "`not_found`: no such vehicle in the account, or no such place.",
		http.StatusInternalServerError: errInternal,
	}), s.getChargeStatement)
}
