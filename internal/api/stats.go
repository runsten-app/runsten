package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
)

// statsInput selects a period and its split.
type statsInput struct {
	Vehicle string    `path:"vehicle" doc:"The vehicle ID."`
	From    time.Time `query:"from" doc:"The start of the period [from, to). Without it, the period starts with the vehicle's first event." example:"2026-09-01T00:00:00+02:00"`
	To      time.Time `query:"to" doc:"The end of the period, excluded; it must come after from. Without it, now." example:"2026-10-01T00:00:00+02:00"`
	TZ      string    `query:"tz" default:"UTC" doc:"The IANA time zone in which days, weeks and months are split, changes of daylight saving time included." example:"Europe/Paris"`
	Bucket  string    `query:"bucket" enum:"day,week,month" doc:"Splits the period into intervals: days, ISO weeks (from Monday) or months. Without it, the totals only."`
	ChargeFilters
}

// bucketName is the split of a period.
type bucketName string

// Schema lists the splits.
func (bucketName) Schema(huma.Registry) *huma.Schema {
	return enumSchema(core.BucketDay, core.BucketWeek, core.BucketMonth)
}

// spanJSON is a sum of durations known by bounds, in seconds: the minimum rounded down,
// the maximum up, so that the true total always lies within.
type spanJSON struct {
	Min int64 `json:"min" minimum:"0"`
	Max int64 `json:"max" minimum:"0"`
}

func spanOf(s core.Span) spanJSON {
	return spanJSON{Min: int64(s.Min / time.Second), Max: int64((s.Max + time.Second - 1) / time.Second)}
}

type tripStatsJSON struct {
	Count              int      `json:"count" minimum:"0" doc:"The trips that started in the period or interval, reconstructed ones included."`
	Reconstructed      int      `json:"reconstructed" minimum:"0"`
	DistanceKm         float64  `json:"distance_km" minimum:"0" doc:"The sum of the known distances; 0 without trips."`
	DistanceUnknown    int      `json:"distance_unknown" minimum:"0" doc:"The trips whose distance is unknown, left out of distance_km."`
	DrivingTimeS       spanJSON `json:"driving_time_s" doc:"The sum of the durations of the observed trips: every total their bounds allow lies within [min, max]."`
	DrivingTimeUnknown int      `json:"driving_time_unknown" minimum:"0" doc:"The trips without a duration: the reconstructed ones."`
	EnergyKWh          float64  `json:"energy_kwh" doc:"The sum of the known energy estimates (ΔSoC × battery capacity)."`
	EnergyUnknown      int      `json:"energy_unknown" minimum:"0"`
	// An average: null over nothing, never 0.
	ConsumptionKWhPer100km *float64            `json:"consumption_kwh_per_100km" doc:"An estimate: the energy over the distance of the trips where both are known and the distance positive, reconstructed ones included. null without such a trip, and for a plug-in hybrid (the vehicle's model.powertrain): its trips' energy is the battery's only, whatever the engine drove. Its trips on the battery alone have one, in fuel.electric."`
	Cost                   costSumJSON         `json:"cost" doc:"The sum of the known costs of the trips (trips.cost), each at the price of the kWh of the 30 days before it: what driving cost, as opposed to what the charges of the period cost. {0, 0} over no trip, and without the account's currency."`
	CostUnknown            int                 `json:"cost_unknown" minimum:"0" doc:"The trips whose cost is unknown, left out of cost: all of them without the account's currency."`
	CostPer100km           null[costSumJSON]   `json:"cost_per_100km" doc:"The cost of the trips whose cost and positive distance are both known, over that distance, for 100 km, in minor units: the lowest rounded down, the highest up. null without such a trip, and for a plug-in hybrid, as consumption_kwh_per_100km."`
	Fuel                   null[fuelStatsJSON] `json:"fuel" doc:"What the engine burned (trips.fuel), for a plug-in hybrid; null for any other vehicle."`
}

type fuelStatsJSON struct {
	Litres    float64           `json:"litres" minimum:"0" doc:"The sum of the known fuel of the trips. What was put in the tank is in refuels.litres."`
	Unknown   int               `json:"unknown" minimum:"0" doc:"The trips whose fuel is unknown, left out of litres: every trip of a source that does not tell it."`
	LPer100km *float64          `json:"l_per_100km" doc:"The fuel over the distance of the trips where both are known and the distance positive, those on the battery alone included: what the car drank, however far the battery took it. null without such a trip."`
	Electric  electricStatsJSON `json:"electric" doc:"The trips driven on the battery alone (trips.fuel.electric)."`
}

type electricStatsJSON struct {
	Count                  int      `json:"count" minimum:"0"`
	DistanceKm             float64  `json:"distance_km" minimum:"0" doc:"The sum of their known distances."`
	ConsumptionKWhPer100km *float64 `json:"consumption_kwh_per_100km" doc:"An estimate, as an electric car's: the energy over the distance of those where both are known and the distance positive. null without such a trip."`
}

func fuelStatsOf(s core.FuelStats) null[fuelStatsJSON] {
	return known(fuelStatsJSON{
		Litres: s.Litres, Unknown: s.Unknown, LPer100km: opt(s.LPer100km, same),
		Electric: electricStatsJSON{
			Count: s.Electric.Count, DistanceKm: s.Electric.DistanceKm, ConsumptionKWhPer100km: opt(s.Electric.KWhPer100km, same),
		},
	})
}

// purposeTotalsJSON are the trips of one purpose.
type purposeTotalsJSON struct {
	Count       int         `json:"count" minimum:"0"`
	DistanceKm  float64     `json:"distance_km" minimum:"0" doc:"The sum of the known distances."`
	Cost        costSumJSON `json:"cost" doc:"The sum of the known costs of the trips (trips.cost)."`
	CostUnknown int         `json:"cost_unknown" minimum:"0" doc:"The trips whose cost is unknown, left out of cost."`
}

type tripsByPurposeJSON struct {
	Business purposeTotalsJSON `json:"business"`
	Commute  purposeTotalsJSON `json:"commute"`
	Personal purposeTotalsJSON `json:"personal"`
	None     purposeTotalsJSON `json:"none" doc:"The trips without a purpose."`
}

func tripsByPurposeOf(b core.TripsByPurpose) tripsByPurposeJSON {
	of := func(t core.PurposeTotals) purposeTotalsJSON {
		return purposeTotalsJSON{
			Count: t.Count, DistanceKm: t.DistanceKm, Cost: costSumJSON{MinMinor: t.Cost.Min, MaxMinor: t.Cost.Max},
			CostUnknown: t.CostUnknown,
		}
	}
	return tripsByPurposeJSON{Business: of(b.Business), Commute: of(b.Commute), Personal: of(b.Personal), None: of(b.None)}
}

// costSumJSON is a sum of costs known by bounds, in minor units of the account's
// currency: every total their bounds allow lies within.
type costSumJSON struct {
	MinMinor int64 `json:"min_minor" minimum:"0"`
	MaxMinor int64 `json:"max_minor" minimum:"0"`
}

type orphanedCostsJSON struct {
	Count       int   `json:"count" minimum:"0"`
	AmountMinor int64 `json:"amount_minor" minimum:"0" doc:"In minor units of the account's currency."`
}

type chargeTypeStatsJSON struct {
	ChargerKWh float64 `json:"charger_kwh" doc:"Energy at the charger including losses, summing known session values rounded to hundredths of a kWh as on the statement."`
	Measured   int     `json:"measured" minimum:"0" doc:"Sessions with a selected charger reading or maker total."`
	Estimated  int     `json:"estimated" minimum:"0" doc:"Sessions estimated from battery energy and efficiency. The remaining sessions after measured and estimated have unknown energy."`

	Count            int         `json:"count" minimum:"0"`
	EnergySoCKWh     float64     `json:"energy_soc_kwh"`
	EnergySoCUnknown int         `json:"energy_soc_unknown" minimum:"0"`
	Cost             costSumJSON `json:"cost" doc:"The sum of the known costs of the charges of this type, as charges.cost."`
	CostUnknown      int         `json:"cost_unknown" minimum:"0"`
	CostEntered      int         `json:"cost_entered" minimum:"0"`
}

type chargesByTypeJSON struct {
	AC      chargeTypeStatsJSON `json:"ac"`
	DC      chargeTypeStatsJSON `json:"dc"`
	Unknown chargeTypeStatsJSON `json:"unknown" doc:"The charges whose type is unknown, as reconstructed ones."`
}

type chargerTotalsJSON struct {
	Sessions      int     `json:"sessions" minimum:"1" doc:"Charges with a selected charger reading or a manufacturer total."`
	Delivered     float64 `json:"delivered_kwh" minimum:"0" doc:"Energy delivered across those sessions, including losses, rounded to hundredths of a kWh per session."`
	Comparable    int     `json:"comparable" minimum:"0" doc:"Sessions with a comparable battery gain."`
	ComparableKWh float64 `json:"comparable_kwh" minimum:"0" doc:"Energy delivered for comparable sessions only."`
	Losses        float64 `json:"losses_kwh" minimum:"0" doc:"Sum of losses for comparable sessions only. Ignore when comparable is zero."`
	Estimated     bool    `json:"estimated" doc:"At least one comparable gain was estimated."`
}

type chargeStatsJSON struct {
	ChargerKWh float64 `json:"charger_kwh" doc:"Energy at the charger including losses, summing known session values rounded to hundredths of a kWh as on the statement."`
	Measured   int     `json:"measured" minimum:"0" doc:"Sessions with a selected charger reading or maker total."`
	Estimated  int     `json:"estimated" minimum:"0" doc:"Sessions estimated from battery energy and efficiency. The remaining sessions after measured and estimated have unknown energy."`

	Charger             null[chargerTotalsJSON] `json:"charger" doc:"Measured charger energy, null when no session reports a total."`
	Supply              null[supplyTotalsJSON]  `json:"supply"`
	Count               int                     `json:"count" minimum:"0" doc:"The charges that started in the period or interval, reconstructed ones included."`
	Reconstructed       int                     `json:"reconstructed" minimum:"0"`
	EnergySoCKWh        float64                 `json:"energy_soc_kwh" doc:"The sum of the known ΔSoC × battery capacity estimates, reconstructed charges included."`
	EnergySoCUnknown    int                     `json:"energy_soc_unknown" minimum:"0"`
	EnergyPowerKWh      float64                 `json:"energy_power_kwh" doc:"The sum of the known integrated power estimates, kept apart from energy_soc_kwh: observed charges only."`
	EnergyPowerUnknown  int                     `json:"energy_power_unknown" minimum:"0"`
	ChargingTimeS       spanJSON                `json:"charging_time_s" doc:"The sum of the durations of the observed charges, as driving_time_s."`
	ChargingTimeUnknown int                     `json:"charging_time_unknown" minimum:"0" doc:"The charges without a duration: the reconstructed ones."`
	Cost                costSumJSON             `json:"cost" doc:"The sum of the known costs of the charges, entered ones included: every total their bounds allow lies within [min_minor, max_minor]. {0, 0} over no charge, and without the account's currency."`
	CostUnknown         int                     `json:"cost_unknown" minimum:"0" doc:"The charges whose cost is unknown, left out of cost: all of them without the account's currency."`
	CostEntered         int                     `json:"cost_entered" minimum:"0" doc:"The charges whose cost was entered, counted in cost."`
	OrphanedCosts       orphanedCostsJSON       `json:"orphaned_costs" doc:"The entered costs that no charge takes (GET /charge-costs/orphans) whose window starts in the period or interval, apart: they are in no cost, which would count twice the charge they were entered for, most often detected again with its tariff's cost."`
	ByType              chargesByTypeJSON       `json:"by_type" doc:"The same figures by type of charge, but the orphaned costs: they have no type."`
}

// ParkedStatsFields sum parked intervals. Exported, as PlaceStatsFields, for
// parkedBandJSON to embed.
type ParkedStatsFields struct {
	Intervals      int     `json:"intervals" minimum:"0" doc:"The stops between consecutive events (trips and charges), counted where the second one starts. If either event is imported, the odometer must be known and unchanged across the stop."`
	TimeS          int64   `json:"time_s" minimum:"0" doc:"Their sure duration, from the latest end of an event to the earliest start of the next."`
	SoCLossPct     float64 `json:"soc_loss_pct" minimum:"0" doc:"The state of charge lost while parked, in points. A rise below the noise threshold counts as 0."`
	SoCLossUnknown int     `json:"soc_loss_unknown" minimum:"0" doc:"The intervals whose loss is unknown: no state of charge at one end, or a rise that only a charge explains."`
	ClimateLeftOut int     `json:"climate_left_out" minimum:"0" doc:"The intervals of at least 6 hours, their loss known, during which a response saw the climate running (the cabin's, or a preconditioning), more than an hour from their ends: a night spent in the car, a pet left in it. They lose far more than the standby, so they are left out of soc_loss_pct_per_day and power_w, as the shorter ones; their loss still counts in soc_loss_pct. Only the responses read while the car was awake tell it, as it is through such a night; 0 for a vehicle that does not tell its climate (Volvo, Polestar, Ford)."`
	// An average: null over nothing.
	SoCLossPctPerDay *float64 `json:"soc_loss_pct_per_day" doc:"The loss of the intervals of at least 6 hours whose loss is known, over their time, per day: just after a drive a car stays awake a while and its state of charge settles, which the shorter stops would count as drain. Those with the climate seen running are left out (climate_left_out). The state of charge has a resolution of one point: meaningful over weeks, not over a night. null when that time is under 12 hours."`
	// An average: null over nothing.
	PowerW      *float64 `json:"power_w" doc:"The mean power lost while parked, in W: the energy of the state of charge lost (the loss × the battery capacity of the event before, else after, as its capacity_kwh) over the time of the intervals of at least 6 hours whose loss and capacity are both known, those with the climate seen running left out (climate_left_out). An estimate, as soc_loss_pct_per_day. null when that time is under 12 hours."`
	SleepReadS  int64    `json:"sleep_read_s" minimum:"0" doc:"The part of time_s the vehicle's responses told whether it slept over, from the fetch of each to its latest confirmation (a Tesla's state, read without waking it); 0 for a vehicle that does not tell it (Volvo, Polestar)."`
	AsleepS     int64    `json:"asleep_s" minimum:"0" doc:"The part of sleep_read_s they told it asleep or out of reach."`
	AsleepShare *float64 `json:"asleep_share" minimum:"0" maximum:"1" doc:"asleep_s over sleep_read_s: the share of the parked time the vehicle slept, as far as it was read. null without sleep_read_s."`
}

type odometerStatsJSON struct {
	StartKm *float64 `json:"start_km" doc:"The odometer when the period or interval starts: the highest reading of the events before it (a trip's odometers at start and end, a charge's at end), else the lowest of its own. null without one."`
	EndKm   *float64 `json:"end_km" doc:"The odometer when it ends: the highest reading of the events that started before. It moves only while driving, and every trip is an event, so it holds over an interval without one. null without a reading."`
	// Not the sum of the trips' distances: those without one, or an imported trip's
	// rounding, would make them differ.
	DistanceKm *float64 `json:"distance_km" doc:"end_km − start_km: the distance the odometer tells. null without both."`
}

// periodStatsJSON are the aggregates of a period.
type periodStatsJSON struct {
	Trips    tripStatsJSON     `json:"trips"`
	Charges  chargeStatsJSON   `json:"charges"`
	Parked   ParkedStatsFields `json:"parked"`
	Odometer odometerStatsJSON `json:"odometer"`
	Refuels  refuelStatsJSON   `json:"refuels"`
}

// refuelStatsJSON are the aggregates of the refuels, apart from the charges': what the
// fuel of a plug-in hybrid cost.
type refuelStatsJSON struct {
	Count         int                `json:"count" minimum:"0" doc:"The refuels dated in the period or interval (filled.before); 0 for a vehicle without a tank."`
	Litres        float64            `json:"litres" minimum:"0" doc:"What was put in: the litres entered with a refuel's cost when there are, else its estimate (refuels.litres)."`
	Cost          costSumJSON        `json:"cost" doc:"The sum of what the refuels cost, apart from charges.cost: what was entered (refuels.cost), else the estimate (refuels.estimate), whose part is in cost_estimated. {0, 0} over no refuel, and without the account's currency."`
	CostEstimated estimatedCostsJSON `json:"cost_estimated" doc:"The estimates counted in cost: a total that holds any is one."`
	CostUnknown   int                `json:"cost_unknown" minimum:"0" doc:"The refuels with neither an entered cost nor an estimate, left out of cost, which is then short of them: all of them without the account's currency."`
	OrphanedCosts orphanedCostsJSON  `json:"orphaned_costs" doc:"The entered costs that no refuel takes (GET /refuel-costs/orphans) whose window starts in the period or interval, apart, as the charges'."`
}

type estimatedCostsJSON struct {
	Count       int   `json:"count" minimum:"0"`
	AmountMinor int64 `json:"amount_minor" minimum:"0" doc:"Their sum, in minor units of the account's currency."`
}

func refuelStatsOf(s core.RefuelStats) refuelStatsJSON {
	return refuelStatsJSON{
		Count: s.Count, Litres: s.Litres, Cost: costSumOf(s.Cost), CostUnknown: s.Cost.Unknown,
		CostEstimated: estimatedCostsJSON{Count: s.Estimated.Count, AmountMinor: s.Estimated.AmountMinor},
		OrphanedCosts: orphanedCostsJSON{Count: s.Orphaned.Count, AmountMinor: s.Orphaned.AmountMinor},
	}
}

// bucketStatsJSON repeats the fields of periodStatsJSON: huma ignores the fields of an
// unexported embedded struct.
type bucketStatsJSON struct {
	Start    time.Time         `json:"start" pattern:"Z$" doc:"The start of the interval, in the requested time zone, written in UTC."`
	End      time.Time         `json:"end" pattern:"Z$" doc:"The end of the interval, excluded."`
	Trips    tripStatsJSON     `json:"trips"`
	Charges  chargeStatsJSON   `json:"charges"`
	Parked   ParkedStatsFields `json:"parked"`
	Odometer odometerStatsJSON `json:"odometer"`
	Refuels  refuelStatsJSON   `json:"refuels"`
}

type distanceBandJSON struct {
	MinKm float64  `json:"min_km" minimum:"0" doc:"The band holds the trips of at least min_km."`
	MaxKm *float64 `json:"max_km" doc:"And of less than max_km; null for the last band, which has no upper limit."`
	Count int      `json:"count" minimum:"0"`
	// An average: null over nothing.
	ConsumptionKWhPer100km *float64 `json:"consumption_kwh_per_100km" doc:"An estimate over the band's trips whose energy is known and distance positive, as trips.consumption_kwh_per_100km. null without such a trip, and for a plug-in hybrid."`
}

type tripsByDistanceJSON struct {
	Bands   []distanceBandJSON `json:"bands" nullable:"false" doc:"The bands, shortest first: less than 5 km, 5 to 20, 20 to 50, 50 to 100, and 100 km or more."`
	LeftOut int                `json:"left_out" minimum:"0" doc:"The trips in no band: the reconstructed ones, which may hold several, and those whose distance is unknown."`
}

// speedJSON is an average speed known by bounds.
type speedJSON struct {
	Min float64  `json:"min" minimum:"0" doc:"The distance over the longest time the trips' bounds allow."`
	Max *float64 `json:"max" doc:"The distance over the shortest; null when the bounds allow no time at all."`
}

type temperatureBandJSON struct {
	MinC            float64 `json:"min_c" doc:"The band holds the trips whose mean outside temperature is at least min_c, in °C."`
	MaxC            float64 `json:"max_c" doc:"And less than max_c: min_c + 5."`
	Count           int     `json:"count" minimum:"0"`
	DistanceKm      float64 `json:"distance_km" minimum:"0" doc:"The sum of the known distances."`
	DistanceUnknown int     `json:"distance_unknown" minimum:"0"`
	// An average: null over nothing.
	ConsumptionKWhPer100km *float64        `json:"consumption_kwh_per_100km" doc:"An estimate over the band's trips whose energy is known and distance positive, as trips.consumption_kwh_per_100km. null without such a trip, and for a plug-in hybrid."`
	Speed                  null[speedJSON] `json:"speed_kmh" doc:"The average speed of the band's trips whose distance is known, in km/h: their distance over their driving time, known by bounds as driving_time_s. A summer of motorway and a winter in town differ by more than the temperature. null without such a trip."`
}

type tripsByTemperatureJSON struct {
	Bands   []temperatureBandJSON `json:"bands" nullable:"false" doc:"Bands of 5 °C, coldest first, from the coldest holding a trip to the warmest, empty ones between included; [] without a trip that tells its temperature."`
	LeftOut int                   `json:"left_out" minimum:"0" doc:"The trips in no band: those without an outside temperature (a vehicle that tells none, as a Volvo or a Polestar; a reconstructed or imported trip; one derived before Runsten kept it), or with one below -60 °C or from 70 °C, taken for a wrong reading."`
}

type parkedBandJSON struct {
	MinC float64 `json:"min_c" doc:"The band holds the parked intervals whose outside temperature is at least min_c, in °C."`
	MaxC float64 `json:"max_c" doc:"And less than max_c: min_c + 5."`
	ParkedStatsFields
}

type parkedByTemperatureJSON struct {
	Bands   []parkedBandJSON `json:"bands" nullable:"false" doc:"Bands of 5 °C as trips_by_temperature's, coldest first, from the coldest holding an interval to the warmest, empty ones between included; [] without an interval that has a temperature. An interval's temperature is the mean of the outside temperatures of the observed trips and charges around it (trips.outside_temp_c, charges.outside_temp_c): the vehicle is not read while it sleeps, and waking it to read one would drain it."`
	LeftOut int              `json:"left_out" minimum:"0" doc:"The intervals in no band: between two events without an outside temperature (a vehicle that tells none, as a Volvo or a Polestar; reconstructed or imported events; events derived before Runsten kept it), or with one out of the bands' bounds, as trips_by_temperature's."`
}

// powerJSON is a mean power known by bounds.
type powerJSON struct {
	Min float64  `json:"min" minimum:"0" doc:"The energy over the longest charging time the charges' bounds allow."`
	Max *float64 `json:"max" doc:"The energy over the shortest; null when the bounds allow no time at all."`
}

type chargeBandTypeJSON struct {
	Count          int             `json:"count" minimum:"0"`
	EnergyPowerKWh float64         `json:"energy_power_kwh" minimum:"0" doc:"The sum of the known integrated power estimates, as charges.energy_power_kwh."`
	PowerKW        null[powerJSON] `json:"power_kw" doc:"The mean power of the charges whose energy_power_kwh is known, in kW: that energy over their charging time, known by bounds as charging_time_s, the pauses of a resumed charge included. null without such a charge."`
}

type chargeBandJSON struct {
	MinC  float64            `json:"min_c" doc:"The band holds the charges whose mean outside temperature is at least min_c, in °C."`
	MaxC  float64            `json:"max_c" doc:"And less than max_c: min_c + 5."`
	Count int                `json:"count" minimum:"0" doc:"The band's charges, those of unknown type included."`
	AC    chargeBandTypeJSON `json:"ac"`
	DC    chargeBandTypeJSON `json:"dc"`
}

type chargesByTemperatureJSON struct {
	Bands   []chargeBandJSON `json:"bands" nullable:"false" doc:"Bands of 5 °C as trips_by_temperature's, coldest first, from the coldest holding a charge to the warmest, empty ones between included; [] without a charge that tells its temperature."`
	LeftOut int              `json:"left_out" minimum:"0" doc:"The charges in no band: those without an outside temperature (a vehicle that tells none, as a Volvo or a Polestar; a reconstructed or imported charge; one derived before Runsten kept it), or with one out of the bands' bounds, as trips_by_temperature's."`
}

type chargesBySoCJSON struct {
	Start   []int `json:"start" nullable:"false" minItems:"101" maxItems:"101" doc:"The charges by the state of charge they started at: start[20] is those that started at 20 %, rounded to the nearest point."`
	End     []int `json:"end" nullable:"false" minItems:"101" maxItems:"101" doc:"The charges by the state of charge they ended at, as start."`
	LeftOut int   `json:"left_out" minimum:"0" doc:"The charges in neither: the reconstructed ones, whose states of charge are readings before and after it, and those whose state of charge is unknown at one end."`
}

// PlaceStatsFields sum the charges of a place, or of a group outside every place.
// Exported, as EventFields, for placeChargesJSON to embed.
type PlaceStatsFields struct {
	Count            int         `json:"count" minimum:"0"`
	Reconstructed    int         `json:"reconstructed" minimum:"0" doc:"The reconstructed charges among them, counted with their energy."`
	EnergySoCKWh     float64     `json:"energy_soc_kwh" doc:"The sum of the known ΔSoC × battery capacity estimates, as charges.energy_soc_kwh."`
	EnergySoCUnknown int         `json:"energy_soc_unknown" minimum:"0"`
	Cost             costSumJSON `json:"cost" doc:"The sum of the known costs of these charges, as charges.cost. Outside every place, only entered costs are known."`
	CostUnknown      int         `json:"cost_unknown" minimum:"0"`
	CostEntered      int         `json:"cost_entered" minimum:"0"`
}

type placeChargesJSON struct {
	Place placeRefJSON `json:"place"`
	PlaceStatsFields
}

type outsideChargesJSON struct {
	AC      PlaceStatsFields `json:"ac"`
	DC      PlaceStatsFields `json:"dc"`
	Unknown PlaceStatsFields `json:"unknown" doc:"Those whose type is unknown, as reconstructed ones."`
}

type chargesByPlaceJSON struct {
	Places     []placeChargesJSON `json:"places" nullable:"false" doc:"The account's places that hold a charge of the period, in the order they were created."`
	Outside    outsideChargesJSON `json:"outside" doc:"The charges at no place with a position, or set outside every place by hand (place_origin hand), by type."`
	NoPosition PlaceStatsFields   `json:"no_position" doc:"The charges without a position that no place takes, nor set outside every place by hand: the DC ones, or all of them without a place marked without_position."`
}

func tripsByDistanceOf(d core.TripsByDistance) tripsByDistanceJSON {
	out := tripsByDistanceJSON{Bands: make([]distanceBandJSON, len(d.Bands)), LeftOut: d.LeftOut}
	for i, b := range d.Bands {
		out.Bands[i] = distanceBandJSON{
			MinKm: b.MinKm, MaxKm: opt(b.MaxKm, same), Count: b.Count,
			ConsumptionKWhPer100km: opt(b.ConsumptionKWhPer100km, same),
		}
	}
	return out
}

func tripsByTemperatureOf(d core.TripsByTemperature) tripsByTemperatureJSON {
	out := tripsByTemperatureJSON{Bands: make([]temperatureBandJSON, len(d.Bands)), LeftOut: d.LeftOut}
	for i, b := range d.Bands {
		out.Bands[i] = temperatureBandJSON{
			MinC: b.MinC, MaxC: b.MinC + core.TemperatureBandC, Count: b.Count,
			DistanceKm: b.DistanceKm, DistanceUnknown: b.DistanceUnknown,
			ConsumptionKWhPer100km: opt(b.ConsumptionKWhPer100km, same),
			Speed: nullOf(b.Speed, func(s core.Rate) speedJSON {
				return speedJSON{Min: s.Min, Max: opt(s.Max, same)}
			}),
		}
	}
	return out
}

func parkedByTemperatureOf(p core.ParkedByTemperature) parkedByTemperatureJSON {
	out := parkedByTemperatureJSON{Bands: make([]parkedBandJSON, len(p.Bands)), LeftOut: p.LeftOut}
	for i, b := range p.Bands {
		out.Bands[i] = parkedBandJSON{MinC: b.MinC, MaxC: b.MinC + core.TemperatureBandC, ParkedStatsFields: parkedStatsOf(b.ParkedStats)}
	}
	return out
}

func chargeBandTypeOf(t core.ChargeBandType) chargeBandTypeJSON {
	return chargeBandTypeJSON{
		Count: t.Count, EnergyPowerKWh: t.EnergyPowerKWh,
		PowerKW: nullOf(t.PowerKW, func(r core.Rate) powerJSON { return powerJSON{Min: r.Min, Max: opt(r.Max, same)} }),
	}
}

func chargesByTemperatureOf(c core.ChargesByTemperature) chargesByTemperatureJSON {
	out := chargesByTemperatureJSON{Bands: make([]chargeBandJSON, len(c.Bands)), LeftOut: c.LeftOut}
	for i, b := range c.Bands {
		out.Bands[i] = chargeBandJSON{
			MinC: b.MinC, MaxC: b.MinC + core.TemperatureBandC, Count: b.Count,
			AC: chargeBandTypeOf(b.AC), DC: chargeBandTypeOf(b.DC),
		}
	}
	return out
}

func chargesBySoCOf(c core.ChargesBySoC) chargesBySoCJSON {
	return chargesBySoCJSON{Start: c.Start[:], End: c.End[:], LeftOut: c.LeftOut}
}

func placeStatsOf(s core.PlaceStats) PlaceStatsFields {
	return PlaceStatsFields{
		Count: s.Count, Reconstructed: s.Reconstructed, EnergySoCKWh: s.EnergySoCKWh, EnergySoCUnknown: s.EnergySoCUnknown,
		Cost: costSumOf(s.Cost), CostUnknown: s.Cost.Unknown, CostEntered: s.Cost.Entered,
	}
}

func chargesByPlaceOf(c core.ChargesByPlace) chargesByPlaceJSON {
	out := chargesByPlaceJSON{
		Places:     make([]placeChargesJSON, len(c.Places)),
		Outside:    outsideChargesJSON{AC: placeStatsOf(c.AC), DC: placeStatsOf(c.DC), Unknown: placeStatsOf(c.UnknownType)},
		NoPosition: placeStatsOf(c.NoPosition),
	}
	for i, p := range c.Places {
		out.Places[i] = placeChargesJSON{Place: placeRefOf(p.Place), PlaceStatsFields: placeStatsOf(p.PlaceStats)}
	}
	return out
}

type statsJSON struct {
	From     time.Time          `json:"from" pattern:"Z$" doc:"The start of the period: the requested one, or the start of the first event. Equal to to when the vehicle has no event."`
	To       time.Time          `json:"to" pattern:"Z$"`
	TimeZone string             `json:"time_zone"`
	Bucket   null[bucketName]   `json:"bucket" doc:"null without a split."`
	Currency null[currencyJSON] `json:"currency" doc:"The account's currency, the unit of the _minor fields; null until it is set, and then no cost is known."`
	Totals   periodStatsJSON    `json:"totals"`
	Buckets  []bucketStatsJSON  `json:"buckets" nullable:"false" doc:"The intervals, oldest first, empty ones included; [] without a split. The first starts at the start of the day, week or month of from, the last ends at the end of the one of the last instant before to."`
	// Over the period only: by interval, they would repeat the bands hundreds of times.
	TripsByDistance      tripsByDistanceJSON      `json:"trips_by_distance" doc:"How the observed trips of the period spread by distance, with or without a split."`
	TripsByTemperature   tripsByTemperatureJSON   `json:"trips_by_temperature" doc:"How the observed trips of the period spread by their mean outside temperature (trips.outside_temp_c), with or without a split."`
	ParkedByTemperature  parkedByTemperatureJSON  `json:"parked_by_temperature" doc:"How the parked intervals of the period, counted as totals.parked, spread by outside temperature: the phantom drain in the cold and in the heat."`
	ChargesByTemperature chargesByTemperatureJSON `json:"charges_by_temperature" doc:"How the observed charges of the period, of the place asked for, spread by their mean outside temperature (charges.outside_temp_c), AC apart from DC."`
	ChargesBySoC         chargesBySoCJSON         `json:"charges_by_soc" doc:"How the observed charges of the period spread by the state of charge they started and ended at."`
	TripsByPurpose       tripsByPurposeJSON       `json:"trips_by_purpose" doc:"The trips of the period, reconstructed ones included, by purpose (trips.purpose), with or without a split."`
	ChargesByPlace       chargesByPlaceJSON       `json:"charges_by_place" doc:"The charges of the period, reconstructed ones included, by the place their cost takes (charges.place), then outside every place by type, then without a position: each charge in one group."`
}

func tripStatsOf(s core.TripStats) tripStatsJSON {
	return tripStatsJSON{
		Count: s.Count, Reconstructed: s.Reconstructed,
		DistanceKm: s.DistanceKm, DistanceUnknown: s.DistanceUnknown,
		DrivingTimeS: spanOf(s.DrivingTime), DrivingTimeUnknown: s.DrivingTimeUnknown,
		EnergyKWh: s.EnergyKWh, EnergyUnknown: s.EnergyUnknown,
		ConsumptionKWhPer100km: opt(s.ConsumptionKWhPer100km, same),
		Cost:                   costSumOf(s.Cost), CostUnknown: s.Cost.Unknown,
		CostPer100km: nullOf(s.CostPer100km, func(r core.MinorRange) costSumJSON {
			return costSumJSON{MinMinor: r.Min, MaxMinor: r.Max}
		}),
	}
}

func costSumOf(s core.CostSum) costSumJSON { return costSumJSON{MinMinor: s.Min, MaxMinor: s.Max} }

func chargeTypeStatsOf(s core.ChargeTypeStats) chargeTypeStatsJSON {
	return chargeTypeStatsJSON{
		ChargerKWh: float64(s.ChargerHundredths) / 100, Measured: s.Measured, Estimated: s.Estimated,
		Count: s.Count, EnergySoCKWh: s.EnergySoCKWh, EnergySoCUnknown: s.EnergySoCUnknown,
		Cost: costSumOf(s.Cost), CostUnknown: s.Cost.Unknown, CostEntered: s.Cost.Entered,
	}
}

func chargeStatsOf(s core.ChargeStats) chargeStatsJSON {
	var supply null[supplyTotalsJSON]
	if s.Supply.Sessions > 0 {
		v := supplyTotalsOf(s.Supply)
		supply = known(v)
	}
	var charger null[chargerTotalsJSON]
	if c := s.Charger; c.Sessions > 0 {
		charger = known(chargerTotalsJSON{Sessions: c.Sessions, Delivered: float64(c.DeliveredHundredths) / 100, Comparable: c.Comparable, ComparableKWh: c.ComparableKWh, Losses: c.LossesKWh, Estimated: c.Estimated})
	}
	return chargeStatsJSON{
		ChargerKWh: float64(s.AC.ChargerHundredths+s.DC.ChargerHundredths+s.UnknownType.ChargerHundredths) / 100,
		Measured:   s.AC.Measured + s.DC.Measured + s.UnknownType.Measured,
		Estimated:  s.AC.Estimated + s.DC.Estimated + s.UnknownType.Estimated,
		Charger:    charger,
		Supply:     supply,
		Count:      s.Count, Reconstructed: s.Reconstructed,
		EnergySoCKWh: s.EnergySoCKWh, EnergySoCUnknown: s.EnergySoCUnknown,
		EnergyPowerKWh: s.EnergyPowerKWh, EnergyPowerUnknown: s.EnergyPowerUnknown,
		ChargingTimeS: spanOf(s.ChargingTime), ChargingTimeUnknown: s.ChargingTimeUnknown,
		Cost: costSumOf(s.Cost), CostUnknown: s.Cost.Unknown, CostEntered: s.Cost.Entered,
		OrphanedCosts: orphanedCostsJSON{Count: s.Orphaned.Count, AmountMinor: s.Orphaned.AmountMinor},
		ByType: chargesByTypeJSON{
			AC: chargeTypeStatsOf(s.AC), DC: chargeTypeStatsOf(s.DC), Unknown: chargeTypeStatsOf(s.UnknownType),
		},
	}
}

func parkedStatsOf(s core.ParkedStats) ParkedStatsFields {
	return ParkedStatsFields{
		Intervals: s.Intervals, TimeS: int64(s.Time / time.Second),
		SoCLossPct: s.SoCLossPct, SoCLossUnknown: s.SoCLossUnknown, ClimateLeftOut: s.ClimateLeftOut,
		SoCLossPctPerDay: opt(s.SoCLossPctPerDay, same), PowerW: opt(s.PowerW, same),
		SleepReadS: int64(s.SleepRead / time.Second), AsleepS: int64(s.Asleep / time.Second),
		AsleepShare: opt(s.AsleepShare, same),
	}
}

func odometerStatsOf(s core.OdometerStats) odometerStatsJSON {
	return odometerStatsJSON{
		StartKm: opt(s.StartKm, same), EndKm: opt(s.EndKm, same), DistanceKm: opt(s.DistanceKm, same),
	}
}

func periodStatsOf(s core.Stats) periodStatsJSON {
	return periodStatsJSON{
		Trips: tripStatsOf(s.Trips), Charges: chargeStatsOf(s.Charges), Parked: parkedStatsOf(s.Parked),
		Odometer: odometerStatsOf(s.Odometer), Refuels: refuelStatsOf(s.Refuels),
	}
}

// loadZone loads an IANA time zone. Local is refused: the server's own zone means
// nothing to the client. So is the empty name, which time.LoadLocation reads as UTC.
func loadZone(name string) (*time.Location, bool) {
	if name == "Local" || name == "" {
		return nil, false
	}
	loc, err := time.LoadLocation(name)
	return loc, err == nil
}

// location loads the time zone of a query.
func location(name string) (*time.Location, error) {
	loc, ok := loadZone(name)
	if !ok {
		return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "tz: unknown time zone")
	}
	return loc, nil
}

// getStats sums the events of a period: an event counts once, in the interval that
// holds the instant that dates it (core.Dated: its start.before).
func (s *Server) getStats(ctx context.Context, in *statsInput) (*body[statsJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	loc, err := location(in.TZ)
	if err != nil {
		return nil, err
	}
	from, to := in.From.UTC(), in.To.UTC()
	if in.To.IsZero() {
		to = s.Clock.Now().UTC()
	}
	if !in.From.IsZero() && !from.Before(to) {
		return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "from must be before to")
	}
	// The history the account does not see is not counted either: the period starts
	// with it at the earliest.
	l, err := s.limitsOf(ctx, sessionFrom(ctx).AccountID)
	if err != nil {
		return nil, err
	}
	if l.NoStats && in.Bucket != "" {
		return nil, apiError(http.StatusForbidden, codeFeatureUnavailable, "the account's offer does not include the statistics by interval")
	}
	fromSet := !in.From.IsZero()
	if h := l.HistoryFrom; !h.IsZero() && (!fromSet || from.Before(h)) {
		from, fromSet = h, true
	}
	var p Period
	if !fromSet || from.Before(to) {
		if p, err = s.Reader.PeriodEvents(ctx, sessionFrom(ctx).AccountID, v.ID, from, to); err != nil {
			return nil, s.internal("events not read", err)
		}
	}
	refuels, _, err := s.refuelHistory(ctx, v.ID)
	if err != nil {
		return nil, err
	}
	if !fromSet {
		from = firstStart(p.Trips, p.Charges, to)
		for _, r := range refuels.Refuels {
			from = minTime(from, r.Dated())
		}
	}
	if l.NoCosts { // no currency: no cost, as before the account chose one
		p.Currency, p.Orphans = core.Value[core.Currency]{}, nil
	}
	out := statsJSON{
		From: from, To: to, TimeZone: loc.String(), Currency: nullOf(p.Currency, currencyOf), Buckets: []bucketStatsJSON{},
	}
	if in.Bucket != "" {
		out.Bucket = known(bucketName(in.Bucket))
	}
	model, err := s.modelNow(ctx, v)
	if err != nil {
		return nil, s.internal("vehicle model not read", err)
	}
	hybrid := model.Powertrain.V == core.PlugInHybrid
	if !from.Before(to) { // no event, and no from
		out.Totals = periodStatsOf(core.Stats{})
		if hybrid {
			out.Totals.Trips.Fuel = fuelStatsOf(core.FuelStats{})
		}
		out.TripsByDistance = tripsByDistanceOf(core.NoTripsByDistance())
		out.TripsByTemperature = tripsByTemperatureOf(core.TripsByTemperature{})
		out.ParkedByTemperature = parkedByTemperatureOf(core.ParkedByTemperature{})
		out.ChargesByTemperature = chargesByTemperatureOf(core.ChargesByTemperature{})
		out.ChargesBySoC = chargesBySoCOf(core.ChargesBySoC{})
		out.ChargesByPlace = chargesByPlaceOf(core.NoChargesByPlace())
		out.TripsByPurpose = tripsByPurposeOf(core.TripsByPurpose{})
		return respond(out), nil
	}
	costs := core.Costs{Params: s.CostParams, Charges: make([]core.Value[core.Cost], len(p.Charges)), Orphans: p.Orphans}
	if !l.NoCosts {
		costs.Charges = s.costs(p.PricedCharges, model.ChargerKW)
	}
	if costs.Trips, err = s.tripCostsOf(ctx, v, model, p.Trips, l); err != nil {
		return nil, s.internal("trip costs not read", err)
	}
	purposes, err := s.tripPurposes(ctx, v.ID, p.Trips, p.Places)
	if err != nil {
		return nil, s.internal("trip purposes not read", err)
	}
	out.TripsByPurpose = tripsByPurposeOf(core.SumByPurpose(p.Trips, purposes, costs.Trips, from, to))
	sleep, err := s.sleepOf(ctx, v.ID, p, to)
	if err != nil {
		return nil, err
	}
	climate, err := s.climateOf(ctx, v.ID, p, from, to)
	if err != nil {
		return nil, err
	}
	sum, err := core.Summarize(p.Trips, p.Charges, costs, p.Places, sleep, climate, from, to, loc, core.Bucket(in.Bucket), in.chargesAt(), s.Params)
	switch {
	case errors.Is(err, core.ErrTooManyBuckets):
		return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "bucket: the period would have more than 400 intervals")
	case err != nil:
		return nil, s.internal("stats not computed", err)
	}
	if hybrid {
		sum = sum.WithoutConsumption()
	}
	estimates := s.refuelEstimates(ctx, refuels, model.FuelKind, from, to)
	if !refuels.Currency.OK { // as the charges': no cost without its unit
		refuels.Costs, refuels.Orphans = nil, nil
	}
	sum.AddRefuels(refuels.Refuels, refuels.Costs, estimates, refuels.Orphans, from, to)
	out.Totals = periodStatsOf(sum.Totals)
	if hybrid {
		out.Totals.Trips.Fuel = fuelStatsOf(sum.Totals.Trips.Fuel)
	}
	out.TripsByDistance, out.ChargesBySoC = tripsByDistanceOf(sum.TripsByDistance), chargesBySoCOf(sum.ChargesBySoC)
	out.TripsByTemperature = tripsByTemperatureOf(sum.TripsByTemperature)
	out.ParkedByTemperature = parkedByTemperatureOf(sum.ParkedByTemperature)
	out.ChargesByTemperature = chargesByTemperatureOf(sum.ChargesByTemperature)
	out.ChargesByPlace = chargesByPlaceOf(sum.ChargesByPlace)
	for i, b := range sum.Buckets {
		out.Buckets = append(out.Buckets, bucketStatsJSON{
			Start: b.Start, End: b.End,
			Trips: tripStatsOf(b.Trips), Charges: chargeStatsOf(b.Charges), Parked: parkedStatsOf(b.Parked),
			Odometer: odometerStatsOf(b.Odometer), Refuels: refuelStatsOf(b.Refuels),
		})
		if hybrid {
			out.Buckets[i].Trips.Fuel = fuelStatsOf(b.Trips.Fuel)
		}
	}
	return respond(out), nil
}

// maxSleepResponses bounds the responses telling whether the vehicle slept that the
// statistics read: a Tesla's state changes a few times a day, so years of them. Beyond,
// the time asleep is unknown rather than slow to read.
const maxSleepResponses = 50_000

// sleepOf reads the vehicle's sleep states over the parked intervals of p: from the end of
// its first event, the one before the period that opens the first interval, to to.
func (s *Server) sleepOf(ctx context.Context, vehicleID string, p Period, to time.Time) ([]core.SleepSpan, error) {
	from := to
	for _, t := range p.Trips {
		from = minTime(from, t.End.Before)
	}
	for _, c := range p.Charges {
		from = minTime(from, c.End.Before)
	}
	if !from.Before(to) {
		return nil, nil
	}
	records, err := s.Readings.SleepReadings(ctx, sessionFrom(ctx).AccountID, vehicleID, from, to, maxSleepResponses+1)
	if err != nil {
		return nil, s.internal("sleep states not read", err)
	}
	if len(records) > maxSleepResponses {
		return nil, nil
	}
	return core.SleepSpans(records), nil
}

// maxClimateResponses bounds the responses telling whether the climate ran that the
// statistics read, within the stops long enough to count in the rate, one every 15 minutes
// of each kind: a year of nights awake is some 15,000 of them. Beyond, no stop is left out
// for its climate rather than the statistics being slow to read.
const maxClimateResponses = 20_000

// climateOf reads the stretches the vehicle's readings saw the climate running within the
// parts of the stops of p whose next event is dated in [from, to) (core.Dated) where it leaves them out of
// the rate (core.ClimateWindows).
func (s *Server) climateOf(ctx context.Context, vehicleID string, p Period, from, to time.Time) ([]core.Interval, error) {
	stops := core.ClimateWindows(p.Trips, p.Charges, from, to, s.Params)
	if len(stops) == 0 {
		return nil, nil
	}
	records, err := s.Readings.ClimateReadings(ctx, sessionFrom(ctx).AccountID, vehicleID, stops, maxClimateResponses+1)
	if err != nil {
		return nil, s.internal("climate states not read", err)
	}
	if len(records) > maxClimateResponses {
		return nil, nil
	}
	return core.ClimateSpans(records), nil
}

// firstStart is the earliest date of the events (core.Dated), or to without any: the
// first instant the statistics count one.
func firstStart(trips []core.Trip, charges []core.Charge, to time.Time) time.Time {
	first := to
	for _, t := range trips {
		first = minTime(first, t.Dated())
	}
	for _, c := range charges {
		first = minTime(first, c.Dated())
	}
	return first
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// registerStats registers the statistics of a vehicle.
func (s *Server) registerStats(api huma.API) {
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getVehicleStats", Method: http.MethodGet, Path: "/vehicles/{vehicle}/stats", Tags: []string{"stats"},
		Summary: "The statistics of a vehicle over a period",
		Description: "Totals of the trips, charges and parked intervals of the period, the odometer at its ends, and, with `bucket`, the same " +
			"figures by day, week or month. An event counts once, in the interval that holds its `start.before`, " +
			"the first instant it had certainly started (a reconstructed event's, the reading that revealed it): " +
			"unlike the lists, which keep the events that may overlap the period, an event across a limit counts " +
			"only where it started. A sum covers the known values, and its `_unknown` companion counts the events " +
			"that lacked one; a sum over no event is 0, an average `null`. Energies, consumption, costs and the " +
			"loss of the state of charge are estimates. At most 400 intervals.",
	}, "The statistics.", map[int]string{
		http.StatusBadRequest: "`invalid_parameter`: `from`, `to`, `tz`, `bucket` or `place`, or more than 400 intervals; " +
			"the message names the parameter.",
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: "`feature_unavailable`: `bucket`, while the " +
			"account's offer leaves out the statistics (`limits.unavailable` of the session).",
		http.StatusNotFound: errVehicle, http.StatusInternalServerError: errInternal,
	}), s.getStats)
}
