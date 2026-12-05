package api

import (
	"context"
	"math"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
)

type factorsInput struct {
	Vehicle string    `path:"vehicle" doc:"The vehicle ID."`
	From    time.Time `query:"from" doc:"The start of the period [from, to) whose consumption is explained. Without it, the fit's window." example:"2026-11-01T00:00:00+01:00"`
	To      time.Time `query:"to" doc:"The end of the period, excluded; it must come after from. Without it, now." example:"2026-12-01T00:00:00+01:00"`
}

type factorsLeftOutJSON struct {
	Reconstructed      int `json:"reconstructed" minimum:"0" doc:"Never seen driving: no duration nor temperature, and maybe several trips."`
	Imported           int `json:"imported" minimum:"0" doc:"Imported from another application, whose energy is another estimate."`
	EnergyUnknown      int `json:"energy_unknown" minimum:"0" doc:"Its energy or its distance unknown, or no distance."`
	Short              int `json:"short" minimum:"0" doc:"Shorter than 2 km: its consumption would be the rounding of the state of charge."`
	Charged            int `json:"charged" minimum:"0" doc:"A charge in the middle of it: its energy is not the drive's."`
	Outlier            int `json:"outlier" minimum:"0" doc:"10 km or more at a consumption below 3 or above 60 kWh/100 km: a wrong reading. A shorter trip is kept whatever its consumption (a cold start)."`
	TemperatureUnknown int `json:"temperature_unknown" minimum:"0" doc:"Without an outside temperature, while most trips tell it and it is a factor."`
}

type factorsFitJSON struct {
	From     time.Time          `json:"from" doc:"The start of the fit's window: 24 months before to, or the start of the history the account sees when later."`
	To       time.Time          `json:"to" doc:"Its end, excluded: the period's."`
	Trips    int                `json:"trips" minimum:"0" doc:"The usable trips that started in the window: the vehicle's usual conditions."`
	MinTrips int                `json:"min_trips" minimum:"0" doc:"The fewest usable trips the fit needs (status not_enough_trips below)."`
	LeftOut  factorsLeftOutJSON `json:"left_out" doc:"The window's trips left out, each by the first reason that applies, in the order of the fields."`
}

type factorsPeriodJSON struct {
	Trips      int     `json:"trips" minimum:"0" doc:"The period's usable trips, by the same rules as the fit's: the consumption explained is theirs."`
	TripsTotal int     `json:"trips_total" minimum:"0" doc:"The trips that started in the period, whatever their kind."`
	DistanceKm float64 `json:"distance_km" minimum:"0" doc:"The distance of the usable trips."`
	MinTrips   int     `json:"min_trips" minimum:"0" doc:"The fewest usable trips the period needs (status not_enough_trips_in_period below)."`
	MinKm      float64 `json:"min_km" minimum:"0" doc:"The least distance they need to cover, as min_trips."`
}

type factorJSON struct {
	Factor string `json:"factor" enum:"cold,heat,trip_length,speed" doc:"cold: the outside temperature below 15 °C, by degree (and what comes with the season: winter tyres, wet roads). heat: above 25 °C (the air conditioning). trip_length: the fixed cost of a trip, warming the cabin and the battery, over its distance. speed: the trip's average speed, squared (the air's drag)."`
	Status string `json:"status" enum:"ok,not_told,not_enough_variety" doc:"ok: its weight is told. not_told: the vehicle does not tell what it rests on (the outside temperature, for most makes), or fewer than 80 % of its trips do. not_enough_variety: its trips do not vary enough in it to tell its weight: 20 trips at least on each side of the threshold (below and above 15 °C, above and below 25 °C, shorter than 10 km and longer than 20 km), speeds whose interquartile range is 15 km/h at least."`
	// The period's mean condition less the usual one, times the factor's coefficient.
	EffectKWhPer100km *float64 `json:"effect_kwh_per_100km" doc:"What the factor added to the period's consumption (negative: took off), against the vehicle's usual conditions, all else equal. null unless status and the response's status are ok."`
	LowKWhPer100km    *float64 `json:"low_kwh_per_100km" doc:"The low end of its 90 % interval (heteroskedasticity-consistent, HC3); null as the effect."`
	HighKWhPer100km   *float64 `json:"high_kwh_per_100km" doc:"Its high end; null as the effect."`
	Significant       bool     `json:"significant" doc:"The interval leaves out zero: the effect can be told from none. false without an effect."`
	PeriodMean        *float64 `json:"period_mean" doc:"The factor's condition over the period's usable trips, by distance, in unit: the mean outside temperature (cold and heat), the mean trip length (its harmonic mean by distance, which is what the fixed cost sees), the mean speed of the trips whose speed is known. null without a trip that tells it, and for a factor not told."`
	UsualMean         *float64 `json:"usual_mean" doc:"The same over the fit's trips: the vehicle's usual condition."`
	Unit              string   `json:"unit" enum:"celsius,km,km_per_h" doc:"The unit of period_mean and usual_mean."`
}

type factorSumJSON struct {
	EffectKWhPer100km float64 `json:"effect_kwh_per_100km" doc:"trip_length's effect plus speed's."`
	LowKWhPer100km    float64 `json:"low_kwh_per_100km" doc:"The low end of the sum's 90 % interval, from their joint uncertainty: narrower than the two intervals added when they offset each other."`
	HighKWhPer100km   float64 `json:"high_kwh_per_100km" doc:"Its high end."`
	Significant       bool    `json:"significant" doc:"The interval leaves out zero."`
	Offset            bool    `json:"offset" doc:"The two effects have opposite signs: short trips that are slow (a cost and a gain), or long ones fast."`
}

type consumptionFactorsJSON struct {
	From   time.Time         `json:"from" doc:"The start of the period: from, else the fit's window's; the history the account does not see is left out."`
	To     time.Time         `json:"to" doc:"The end of the period, excluded."`
	Status string            `json:"status" enum:"ok,not_enough_trips,not_enough_trips_in_period,no_consumption" doc:"ok: the consumption is explained. not_enough_trips: the fit has fewer usable trips than fit.min_trips. not_enough_trips_in_period: the period has fewer than period.min_trips, or they cover less than period.min_km. no_consumption: a plug-in hybrid (the vehicle's model.powertrain), whose trips' energy is the battery's only, as in the statistics."`
	Fit    factorsFitJSON    `json:"fit" doc:"The trips the vehicle's usual conditions and the factors' weights are fitted on."`
	Period factorsPeriodJSON `json:"period" doc:"The period's trips."`
	// usual + Σ effects + rest = actual.
	UsualKWhPer100km   *float64            `json:"usual_kwh_per_100km" doc:"The vehicle's consumption in its usual conditions: that of the fit's trips, their energy over their distance. null unless status is ok."`
	ActualKWhPer100km  *float64            `json:"actual_kwh_per_100km" doc:"The period's: its usable trips' energy over their distance; it may differ a little from the statistics', which count every trip. null unless status is ok."`
	RestKWhPer100km    *float64            `json:"rest_kwh_per_100km" doc:"What the factors do not tell (the driving, the load, the wind, the climbs, a factor not told or without enough variety): usual_kwh_per_100km plus the factors' effects plus the rest is actual_kwh_per_100km, each rounded to the thousandth. null unless status is ok."`
	Factors            []factorJSON        `json:"factors" nullable:"false" doc:"Every factor, in a fixed order (cold, heat, trip_length, speed), each with its status. Fitted together, each effect is the factor's own, the others held."`
	TripLengthAndSpeed null[factorSumJSON] `json:"trip_length_and_speed" doc:"trip_length and speed together, which move together (short trips are slow) and may offset each other; null unless both have an effect."`
}

// factorUnits are the units of each factor's means.
var factorUnits = map[core.Factor]string{
	core.FactorCold: "celsius", core.FactorHeat: "celsius", core.FactorTripLength: "km", core.FactorSpeed: "km_per_h",
}

// getConsumptionFactors tells what weighed on the consumption of a period, fitted on
// the vehicle's trips of the 24 months before its end. Computed on each read.
func (s *Server) getConsumptionFactors(ctx context.Context, in *factorsInput) (*body[consumptionFactorsJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	from, to := in.From.UTC(), in.To.UTC()
	if in.To.IsZero() {
		to = s.Clock.Now().UTC()
	}
	if !in.From.IsZero() && !from.Before(to) {
		if in.To.IsZero() {
			return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "from must be before to, now when to is omitted")
		}
		return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "from must be before to")
	}
	l, err := s.limitsOf(ctx, sessionFrom(ctx).AccountID)
	if err != nil {
		return nil, err
	}
	p := core.DefaultFactorParams()
	// Neither the fit nor the period reads the history the account does not see.
	fit := core.Interval{From: to.AddDate(0, -p.WindowMonths, 0), To: to}
	if h := l.HistoryFrom; !h.IsZero() && fit.From.Before(h) {
		fit.From = h
	}
	if in.From.IsZero() {
		from = fit.From
	}
	if h := l.HistoryFrom; !h.IsZero() && from.Before(h) {
		from = h
	}
	model, err := s.modelNow(ctx, v)
	if err != nil {
		return nil, s.internal("vehicle model not read", err)
	}
	if model.Powertrain.V == core.PlugInHybrid {
		// Its trips' energy is the battery's only: nothing to fit, nothing read.
		return respond(noConsumption(from, to, fit, p)), nil
	}
	readFrom := minTime(fit.From, from)
	var trips []core.Trip
	var charges []core.Charge
	if readFrom.Before(to) {
		ev, err := s.Reader.PeriodEvents(ctx, sessionFrom(ctx).AccountID, v.ID, readFrom, to)
		if err != nil {
			return nil, s.internal("events not read", err)
		}
		trips, charges = ev.Trips, ev.Charges
	}
	f := core.ExplainConsumption(trips, charges, fit, core.Interval{From: from, To: to}, p)
	status := string(f.Status)
	lo := f.LeftOut
	out := consumptionFactorsJSON{
		From: from, To: to, Status: status,
		Fit: factorsFitJSON{
			From: fit.From, To: fit.To, Trips: f.FitTrips, MinTrips: p.MinTrips,
			LeftOut: factorsLeftOutJSON{
				Reconstructed: lo.Reconstructed, Imported: lo.Imported, EnergyUnknown: lo.EnergyUnknown, Short: lo.Short,
				Charged: lo.Charged, Outlier: lo.Outlier, TemperatureUnknown: lo.TemperatureUnknown,
			},
		},
		Period: factorsPeriodJSON{
			Trips: f.PeriodTrips, TripsTotal: f.PeriodTripsTotal, DistanceKm: round2(f.PeriodDistanceKm),
			MinTrips: p.PeriodMinTrips, MinKm: p.PeriodMinKm,
		},
		UsualKWhPer100km: opt(f.Usual, round3), ActualKWhPer100km: opt(f.Actual, round3),
		Factors: []factorJSON{},
		TripLengthAndSpeed: nullOf(f.LengthAndSpeed, func(s core.FactorSum) factorSumJSON {
			return factorSumJSON{
				LowKWhPer100km: round3(s.Low), HighKWhPer100km: round3(s.High), Significant: s.Significant, Offset: s.Offset,
			}
		}),
	}
	for _, w := range f.Factors {
		out.Factors = append(out.Factors, factorJSON{
			Factor: string(w.Factor), Status: string(w.Status),
			EffectKWhPer100km: opt(w.Effect, round3), LowKWhPer100km: opt(w.Low, round3), HighKWhPer100km: opt(w.High, round3),
			Significant: w.Significant, PeriodMean: opt(w.PeriodMean, round2), UsualMean: opt(w.UsualMean, round2),
			Unit: factorUnits[w.Factor],
		})
	}
	// The sum and the rest from the figures as rounded, so that they still add up.
	if out.TripLengthAndSpeed.ok {
		var sum float64
		for _, x := range out.Factors {
			if (x.Factor == string(core.FactorTripLength) || x.Factor == string(core.FactorSpeed)) && x.EffectKWhPer100km != nil {
				sum += *x.EffectKWhPer100km
			}
		}
		out.TripLengthAndSpeed.v.EffectKWhPer100km = round3(sum)
	}
	if f.Rest.OK {
		rest := *out.ActualKWhPer100km - *out.UsualKWhPer100km
		for _, x := range out.Factors {
			if x.EffectKWhPer100km != nil {
				rest -= *x.EffectKWhPer100km
			}
		}
		rest = round3(rest)
		out.RestKWhPer100km = &rest
	}
	return respond(out), nil
}

// noConsumption is the answer for a plug-in hybrid: no fit, every factor not told.
func noConsumption(from, to time.Time, fit core.Interval, p core.FactorParams) consumptionFactorsJSON {
	out := consumptionFactorsJSON{
		From: from, To: to, Status: "no_consumption",
		Fit:    factorsFitJSON{From: fit.From, To: fit.To, MinTrips: p.MinTrips},
		Period: factorsPeriodJSON{MinTrips: p.PeriodMinTrips, MinKm: p.PeriodMinKm},
	}
	for _, f := range core.Factors {
		out.Factors = append(out.Factors, factorJSON{Factor: string(f), Status: string(core.FactorNotTold), Unit: factorUnits[f]})
	}
	return out
}

// round3 and round2 keep the figures to what they mean, a thousandth of a kWh/100 km at
// most: their last digits would differ between processors (a fused multiply-add).
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// registerConsumptionFactors registers what weighed on a vehicle's consumption.
func (s *Server) registerConsumptionFactors(api huma.API) {
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getVehicleConsumptionFactors", Method: http.MethodGet, Path: "/vehicles/{vehicle}/consumption-factors",
		Tags:    []string{"stats"},
		Summary: "What weighed on a vehicle's consumption over a period",
		Description: "Each factor's weight on the consumption of the period, in kWh/100 km, against the vehicle's usual " +
			"conditions: the cold, the heat, the length of the trips and their speed. A weighted least squares fit of the " +
			"consumption of the vehicle's own trips that started in the 24 months before `to` (within the history the account " +
			"sees), each weighted by its distance, on the four factors together: observed trips only, of 2 km at least, " +
			"without a charge in their middle; a trip's speed is its distance over the middle of its duration's bounds, " +
			"unknown when they are more than 1.5 apart or below 5 km/h (it then weighs nothing). The usual consumption, " +
			"plus the factors' effects, plus the rest, is the period's consumption, exactly. An estimate on an estimate: " +
			"a trip's energy is its change of the state of charge times the battery's capacity, and the factors are what " +
			"two readings a trip can tell: no regeneration, no acceleration, no climb along the way. Computed on each " +
			"request from the trips, nothing stored: a rebuild of the derived data changes it as it changes the statistics.",
	}, "What weighed on the consumption.", map[int]string{
		http.StatusBadRequest:   "`invalid_parameter`: `from` or `to`; the message names the parameter.",
		http.StatusUnauthorized: errUnauthorized, http.StatusNotFound: errVehicle, http.StatusInternalServerError: errInternal,
	}), s.getConsumptionFactors)
}
