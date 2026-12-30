package core

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// CostParams are the assumptions of the cost of a charge. The vehicle reports no energy
// meter: the cost is billed on the grid side, the energy is known on the battery side
// (ΔSoC × capacity), and a charging efficiency bridges the two.
type CostParams struct {
	// EfficiencyAC is the share of the grid energy that reaches the battery on an AC
	// charger. Assumption: 0.88, from ADAC's 2026 wallbox measurements at 11 kW (0.93 to
	// 0.95 from 10 to 90 %), Green NCAP's EX30 (0.91) and ADAC Ecotest's EX30 (0.86) and
	// XC40 (0.83) from 0 to 100 %. A domestic socket loses more: a place can override it.
	EfficiencyAC float64
	// EfficiencyDC is the share of the energy metered by a DC charger that reaches the
	// battery. Assumption: 0.95, from ADAC's 2025 measurements (1 to 4 % lost with a warm
	// battery, 6 to 10 % with a cold one).
	EfficiencyDC float64
	// MinSoCRise is the SoC rise, in points, below which the energy billed rests on the
	// integrated power rather than on the SoC change, when the power was integrated: a
	// small charge (solar, a top-up) barely moves the SoC, which the vehicle reports in
	// whole points or close to it. 0.7 kWh into a 107 kWh battery reads 66 % → 66 %.
	// The derivation's MinChargeSoC: a smaller rise is noise.
	MinSoCRise float64
}

// DefaultCostParams returns the assumptions used without explicit configuration.
func DefaultCostParams() CostParams {
	return CostParams{EfficiencyAC: 0.88, EfficiencyDC: 0.95, MinSoCRise: DefaultParams().MinChargeSoC}
}

// Currency is an ISO 4217 currency, with its number of minor digits.
type Currency struct {
	Code        string
	MinorDigits int
}

// currencies are those accepted: their ISO 4217 minor digits are those that browsers
// format (CLDR), so that an amount reads the same on both sides.
var currencies = []Currency{
	{"CHF", 2},
	{"CZK", 2},
	{"DKK", 2},
	{"EUR", 2},
	{"GBP", 2},
	{"ISK", 0},
	{"NOK", 2},
	{"PLN", 2},
	{"RON", 2},
	{"SEK", 2},
	{"USD", 2},
}

// Currencies returns the accepted currencies, sorted by code.
func Currencies() []Currency { return slices.Clone(currencies) }

// CurrencyOf returns the accepted currency of code.
func CurrencyOf(code string) (Currency, bool) {
	i := slices.IndexFunc(currencies, func(c Currency) bool { return c.Code == code })
	if i < 0 {
		return Currency{}, false
	}
	return currencies[i], true
}

// Place is a named circle, with the tariff of the charges it holds.
type Place struct {
	ID, Name string
	Position Position
	RadiusM  float64
	Location *time.Location // zone of the tariff's days and windows; UTC if nil
	// WithoutPosition makes the place take the AC charges and those of unknown type that
	// have no position.
	WithoutPosition bool
	// MaxPowerKW is the charger's power, which bounds the energy of each price segment.
	MaxPowerKW Value[float64]
	// Efficiency replaces the default of CostParams for the charges of the place.
	Efficiency Value[float64]
	Tariff     []TariffVersion
	// Rule gives the trips to or from the place a purpose (PurposeOf).
	Rule Value[PurposeRule]
}

// Prices is the price schedule of the place.
func (p Place) Prices() PriceSchedule { return Tariff{Location: p.Location, Versions: p.Tariff} }

// known is a present value, read at an unknown time.
func known[T any](v T) Value[T] { return Value[T]{V: v, OK: true} }

// isDC tells whether the charge is known to be DC.
func isDC(c Charge) bool { return c.Type.OK && c.Type.V == DC }

// earthRadiusM is the mean radius of the Earth (IUGG).
const earthRadiusM = 6_371_008.8

// distanceM is the great-circle distance between a and b (haversine).
func distanceM(a, b Position) float64 {
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }
	dLat, dLon := rad(b.Lat-a.Lat), rad(b.Lon-a.Lon)
	h := math.Pow(math.Sin(dLat/2), 2) + math.Cos(rad(a.Lat))*math.Cos(rad(b.Lat))*math.Pow(math.Sin(dLon/2), 2)
	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(h)))
}

// PlaceMark is the place of a charge set by hand: a place of the account, or, PlaceID
// absent, outside every place. Its position no longer decides it: the vehicle may have
// told it late, or not at all. It is not derived: the store keeps it apart and finds its
// charge again after a rebuild, as an entered cost's.
type PlaceMark struct {
	PlaceID Value[string]
}

// outsideByHand tells whether the user set the charge outside every place.
func outsideByHand(c Charge) bool { return c.PlaceMark.OK && !c.PlaceMark.V.PlaceID.OK }

// PlaceOf is the place of a charge: the one set by hand (PlaceMark), else the nearest
// one whose circle holds its position, its edge included. A charge without a position
// takes the place marked WithoutPosition, unless it is DC: a DC charge is never at home
// by default. The API allows one such place; given several, and between places at the
// same distance, the first in places wins, so callers pass them in a stable order. A
// place set by hand that places lacks counts as none set.
func PlaceOf(c Charge, places []Place) (Place, bool) {
	i := placeIndex(c, places)
	if i < 0 {
		return Place{}, false
	}
	return places[i], true
}

// ChargesAt filters by place and charging type. The zero value keeps every charge.
type ChargesAt struct {
	Group PlaceGroup
	Type  ChargeType
	// PlaceID is the place of PlaceGroupPlace: one the account does not have keeps none.
	PlaceID string
}

// PlaceGroup is a group of ChargesByPlace.
type PlaceGroup string

// The groups of ChargesByPlace.
const (
	PlaceGroupAny        PlaceGroup = ""
	PlaceGroupPlace      PlaceGroup = "place"       // the charges PlaceOf puts at a place
	PlaceGroupElsewhere  PlaceGroup = "elsewhere"   // outside and no_position together
	PlaceGroupOutside    PlaceGroup = "outside"     // with a position outside every place, or set outside by hand
	PlaceGroupNoPosition PlaceGroup = "no_position" // without a position, at no place, not set by hand
)

// Keeps tells whether c belongs to the group, as ChargesByPlace counts it.
func (at ChargesAt) Keeps(c Charge, places []Place) bool {
	// Match the shares of a trip's price: an unknown type counts as AC.
	if at.Type != "" && (at.Type == DC) != isDC(c) {
		return false
	}
	switch at.Group {
	case PlaceGroupElsewhere:
		return placeIndex(c, places) < 0
	case PlaceGroupPlace:
		i := placeIndex(c, places)
		return i >= 0 && places[i].ID == at.PlaceID
	case PlaceGroupOutside:
		return (c.Position.OK || outsideByHand(c)) && placeIndex(c, places) < 0
	case PlaceGroupNoPosition:
		return !c.Position.OK && !outsideByHand(c) && placeIndex(c, places) < 0
	default:
		return true
	}
}

// placeIndex is the index of PlaceOf's place in places, or -1.
func placeIndex(c Charge, places []Place) int {
	if m := c.PlaceMark; m.OK {
		if !m.V.PlaceID.OK {
			return -1
		}
		if i := slices.IndexFunc(places, func(p Place) bool { return p.ID == m.V.PlaceID.V }); i >= 0 {
			return i
		}
	}
	if !c.Position.OK {
		if isDC(c) {
			return -1
		}
		return slices.IndexFunc(places, func(p Place) bool { return p.WithoutPosition })
	}
	return placeAtIndex(c.Position.V, places)
}

// PlaceAt is the place of a position: the nearest one whose circle holds it, its edge
// included; between places at the same distance, the first in places.
func PlaceAt(pos Position, places []Place) (Place, bool) {
	i := placeAtIndex(pos, places)
	if i < 0 {
		return Place{}, false
	}
	return places[i], true
}

func placeAtIndex(pos Position, places []Place) int {
	best := -1
	var bestM float64
	for i, p := range places {
		if d := distanceM(pos, p.Position); d <= p.RadiusM && (best < 0 || d < bestM) {
			best, bestM = i, d
		}
	}
	return best
}

// EnteredCost is the cost of a charge entered by the user. It is not derived: it names
// its charge by DetectedAt, and keeps the charge's window [Start.After, End.Before] at
// the time it was entered, to find the charge again should a rebuild move DetectedAt.
type EnteredCost struct {
	ChargeDetectedAt          time.Time
	WindowAfter, WindowBefore time.Time
	AmountMinor               int64          // what was paid, in minor units; 0 is free
	EnergyKWh                 Value[float64] // billed energy, from the receipt
	Note                      string
	ImportFingerprint         string // non-empty for costs imported from a receipt/statement
}

// CostSource tells where a cost comes from.
type CostSource string

// Cost sources.
const (
	CostTariff  CostSource = "tariff"
	CostEntered CostSource = "entered"
	// CostImported is what the source of an imported charge says it cost.
	CostImported CostSource = "imported"
)

// Cost is the cost of a charge: every amount its bounds allow lies in [Min, Max], in
// minor units of Currency. An entered cost has Min = Max.
type Cost struct {
	Supply   SupplyTotals
	Currency Currency
	Min, Max int64
	Source   CostSource
	Place    Value[Place] // the place of the charge
	// EnergyKWh is the delivered total for a tariff (charger, maker, or estimate).
	// Supply.Grid is the purchased part when attributed. Entered costs use receipt kWh.
	EnergyKWh Value[float64]
	// Efficiency is the one applied to estimate EnergyKWh; unknown for an entered cost,
	// and for an energy drawn from the grid, which none stands between.
	Efficiency Value[float64]
	Note       string
}

// Pricing is what the costs of a vehicle's charges depend on, besides the charges and
// the entered costs.
type Pricing struct {
	Currency Value[Currency] // without it, no cost is known
	Places   []Place
	// OnboardChargerKW is the vehicle's AC charging power, which bounds the AC charges
	// with the place's: a Pricing is a vehicle's. Unknown without its variant.
	OnboardChargerKW Value[float64]
	Params           CostParams
}

// Costs are the costs of a list of charges: Charges[i] is the cost of the i-th charge,
// unknown when absent. Orphans are the entered costs that no charge takes. Trips[i] is
// the cost of the i-th trip of a list, as TripCosts gives it.
type Costs struct {
	Params  CostParams // Used for charger estimates even without a tariff.
	Charges []Value[Cost]
	Orphans []EnteredCost
	Trips   []Value[TripCost]
}

// Costs attaches the entered costs to the charges, and gives the cost of each charge.
func (pr Pricing) Costs(charges []Charge, entered []EnteredCost) Costs {
	attached, orphans := AttachCosts(charges, entered)
	out := Costs{Params: pr.Params, Charges: make([]Value[Cost], len(charges)), Orphans: orphans}
	for i, c := range charges {
		out.Charges[i] = pr.ChargeCost(c, attached[i])
	}
	return out
}

// minorEpsilon absorbs the float error of an amount in minor units before rounding: an
// exact 5.00 may come out as 499.9999999.
const minorEpsilon = 1e-6

// ChargeCost is the cost of a charge. An entered cost replaces the tariff's, and so does
// the cost an imported charge's source gives, in the account's currency. Otherwise
// the tariff uses the selected charger total, then the maker's measurement,
// then the battery gain divided by efficiency. Within [Start.After, End.Before]
// the minimum fills the cheapest price segments first, the
// maximum the dearest, each segment holding at most the maximum power times its
// duration. Without a
// maximum power, or if the segments cannot hold the energy at that power (the power was
// underestimated), there is no such limit.
//
// A window of no duration, as a reconstructed charge between two readings at the same
// time may have, takes the price at that instant.
//
// The cost is unknown without a currency, without a place (and no entered cost),
// without the charge's energy, or when a part of the window has no price.
func (pr Pricing) ChargeCost(c Charge, entered Value[EnteredCost]) Value[Cost] {
	if !pr.Currency.OK {
		return Value[Cost]{}
	}
	place, atPlace := PlaceOf(c, pr.Places)
	cost := Cost{Currency: pr.Currency.V}
	if atPlace {
		cost.Place = known(place)
	}
	if entered.OK {
		e := entered.V
		cost.Min, cost.Max, cost.Source = e.AmountMinor, e.AmountMinor, CostEntered
		cost.EnergyKWh, cost.Note = e.EnergyKWh, e.Note
		return known(cost)
	}
	if p := c.PaidCost; p.OK && p.V.Currency == pr.Currency.V.Code {
		cost.Min, cost.Max, cost.Source = p.V.Minor, p.V.Minor, CostImported
		return known(cost)
	}
	if !atPlace || c.Measurement.AgreedKWh.OK {
		return Value[Cost]{}
	}
	energy, eta := pr.billedEnergy(c, place)
	if !energy.OK {
		return Value[Cost]{}
	}

	if m := c.Measurement.Selected; m != nil && m.Supply != nil {
		cost.Supply = m.ValueSupply(place, pr.Currency.V)
		if !cost.Supply.Spend.OK {
			return Value[Cost]{}
		}
		cost.Min, cost.Max = cost.Supply.Spend.V, cost.Supply.Spend.V
		cost.Source, cost.EnergyKWh = CostTariff, energy
		return known(cost)
	}
	from, to := span(c)
	segs := place.Prices().Segments(from, to)
	if !covers(segs, from, to) {
		return Value[Cost]{}
	}
	lo, hi := allocate(segs, energy.V, pr.maxPower(c, place))
	cost.Min, cost.Max = round(lo, hi, pr.Currency.V.MinorDigits)
	cost.Source, cost.EnergyKWh, cost.Efficiency = CostTariff, energy, eta
	return known(cost)
}

// HasTariff reports whether a charger total could give this charge a tariff
// price even when no energy is available from the vehicle.
func (pr Pricing) HasTariff(c Charge) bool {
	place, ok := PlaceOf(c, pr.Places)
	if !pr.Currency.OK || !ok {
		return false
	}
	from, to := span(c)
	return covers(place.Prices().Segments(from, to), from, to)
}

// billedEnergy uses the same selected total as the energy balance. Charger and
// maker totals already include losses. Only a battery estimate needs efficiency.
func (pr Pricing) billedEnergy(c Charge, place Place) (energy, eta Value[float64]) {
	if m := c.Measurement.Selected; m != nil {
		return known(m.KWh), Value[float64]{}
	}
	if c.Measurement.AgreedKWh.OK {
		return c.Measurement.AgreedKWh, Value[float64]{}
	}
	if c.EnergyGridKWh.OK {
		return c.EnergyGridKWh, Value[float64]{}
	}
	charged := pr.chargeEnergy(c)
	if !charged.OK {
		return Value[float64]{}, Value[float64]{}
	}
	e := pr.efficiency(c, place)
	return known(charged.V / e), known(e)
}

// Unpriced tells whether the cost of a charge is unknown for want of a price only: it is
// at a place, has neither an entered nor an imported cost nor an unknown energy, and part
// of its window has no price, before the first version of the tariff. It gives the
// place, whose tariff from an earlier day would give the charge a cost.
func (pr Pricing) Unpriced(c Charge, entered Value[EnteredCost]) (Place, bool) {
	paid := c.PaidCost.OK && c.PaidCost.V.Currency == pr.Currency.V.Code
	if !pr.Currency.OK || entered.OK || paid {
		return Place{}, false
	}
	place, ok := PlaceOf(c, pr.Places)
	if !ok {
		return Place{}, false
	}
	if e, _ := pr.billedEnergy(c, place); !e.OK {
		return Place{}, false
	}
	from, to := span(c)
	return place, !covers(place.Prices().Segments(from, to), from, to)
}

// chargeEnergy is the energy that reached the battery, which the cost bills: the one
// the vehicle measured (EnergyMeasuredKWh) when it has a counter; else EnergySoCKWh,
// unless the SoC rose by less than MinSoCRise and the power was integrated
// (EnergyPowerKWh). Assumption: the charging power the vehicle reports is what went into
// the battery, as the SoC change.
func (pr Pricing) chargeEnergy(c Charge) Value[float64] {
	gain, _ := pr.batteryGain(c)
	return gain
}

// span is the time a charge's energy went through: [Start.After, End.Before], or an
// instant for a window of no duration.
func span(c Charge) (from, to time.Time) {
	from, to = c.Start.After, c.End.Before
	if !to.After(from) {
		to = from.Add(time.Nanosecond)
	}
	return from, to
}

// efficiency is the place's, or the default of the charge's type. Assumption: a charge
// of unknown type (a reconstructed one) took place at home, on an AC charger.
func (pr Pricing) efficiency(c Charge, place Place) float64 {
	switch {
	case place.Efficiency.OK:
		return place.Efficiency.V
	case isDC(c):
		return pr.Params.EfficiencyDC
	default:
		return pr.Params.EfficiencyAC
	}
}

// Efficiency is the charging efficiency of a charge: the place's when it is at one that
// states one, else the default of its type. The billed capacity estimate rests on the
// same one a tariff's cost applies to that charge.
func (pr Pricing) Efficiency(c Charge) float64 {
	place, _ := PlaceOf(c, pr.Places)
	return pr.efficiency(c, place)
}

// GridEnergy returns the charger-side energy for a statement, even without
// a tariff. Only estimated energy carries an efficiency.
func (pr Pricing) GridEnergy(c Charge) (energy, eta Value[float64]) {
	place, _ := PlaceOf(c, pr.Places)
	return pr.billedEnergy(c, place)
}

// maxPower is the lowest known of the place's power and, unless the charge is DC (which
// bypasses it), the vehicle's onboard charger.
func (pr Pricing) maxPower(c Charge, place Place) Value[float64] {
	p := place.MaxPowerKW
	if o := pr.OnboardChargerKW; o.OK && !isDC(c) && (!p.OK || o.V < p.V) {
		p = o
	}
	return p
}

// round gives [lo, hi] in minor units: lo rounded down and hi up, so that every amount
// the bounds allow lies within, as the durations. A single amount (one price over the
// window) is rounded to the nearest: its rounding is not an uncertainty of the time.
func round(lo, hi float64, digits int) (lower, upper int64) {
	scale := math.Pow10(digits)
	lo, hi = lo*scale, hi*scale
	if hi-lo < minorEpsilon {
		n := int64(math.Round(lo))
		return n, n
	}
	return int64(math.Floor(lo + minorEpsilon)), int64(math.Ceil(hi - minorEpsilon))
}

// covers tells whether segs cover [from, to) without a gap.
func covers(segs []PriceSegment, from, to time.Time) bool {
	at := from
	for _, s := range segs {
		if !s.From.Equal(at) {
			return false
		}
		at = s.To
	}
	return len(segs) > 0 && at.Equal(to)
}

// allocate gives the lowest and highest amounts of energy over segs. Filling the
// cheapest segments first is exact for the minimum: one total, a cap per segment.
func allocate(segs []PriceSegment, energy float64, powerKW Value[float64]) (lo, hi float64) {
	caps := make([]float64, len(segs))
	var total float64
	for i, s := range segs {
		caps[i] = powerKW.V * s.To.Sub(s.From).Hours()
		total += caps[i]
	}
	capped := powerKW.OK && total >= energy
	order := make([]int, len(segs))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(segs[a].PricePerKWh, segs[b].PricePerKWh) })
	fill := func(order []int) float64 {
		left, amount := energy, 0.0
		for _, i := range order {
			if left <= 0 {
				break
			}
			e := left
			if capped {
				e = min(left, caps[i])
			}
			amount += e * segs[i].PricePerKWh
			left -= e
		}
		return amount
	}
	lo = fill(order)
	slices.Reverse(order)
	return lo, fill(order)
}

// AttachCosts finds the charge of each entered cost: the charge detected at the same
// time; otherwise the only charge whose window overlaps the one kept (a change of the
// detection moved DetectedAt), sharing more than an end. attached[i] is the entered cost
// of charges[i].
//
// A charge takes at most one entered cost, and an imported one none: its cost is its
// source's or its tariff's. An exact match comes first, and a charge so taken is no
// candidate for an overlap. Two entered costs that point to the same charge
// otherwise are both orphaned, as are those that overlap no charge or several: the user
// settles them, nothing is attached by guess.
func AttachCosts(charges []Charge, entered []EnteredCost) (attached []Value[EnteredCost], orphans []EnteredCost) {
	of, left := attach(len(charges), len(entered),
		func(i, j int) bool {
			return !charges[i].Import.OK && charges[i].DetectedAt.Equal(entered[j].ChargeDetectedAt)
		},
		func(i, j int) bool {
			c, e := charges[i], entered[j]
			return !c.Import.OK && c.Start.After.Before(e.WindowBefore) && e.WindowAfter.Before(c.End.Before)
		})
	attached = make([]Value[EnteredCost], len(charges))
	for i, j := range of {
		if j >= 0 {
			attached[i] = known(entered[j])
		}
	}
	for _, j := range left {
		orphans = append(orphans, entered[j])
	}
	return attached, orphans
}

// attach finds the event of each entered cost, by their indexes: the one exact tells,
// first come first served; otherwise the only one left overlaps tells. of[i] is the cost
// of event i, -1 without one; orphans are the costs no event takes, in their order.
func attach(events, entered int, exact, overlaps func(event, cost int) bool) (of, orphans []int) {
	of = make([]int, events)
	for i := range of {
		of[i] = -1
	}
	var pending []int
costs:
	for j := range entered {
		for i := range of {
			if exact(i, j) {
				if of[i] >= 0 {
					break
				}
				of[i] = j
				continue costs
			}
		}
		pending = append(pending, j)
	}

	target := make([]int, len(pending)) // the event each pending cost overlaps alone, or negative
	claims := make([]int, events)
	for k, j := range pending {
		target[k] = -1
		for i := range of {
			if of[i] >= 0 || !overlaps(i, j) {
				continue
			}
			if target[k] != -1 {
				target[k] = -2 // several
				break
			}
			target[k] = i
		}
		if target[k] >= 0 {
			claims[target[k]]++
		}
	}
	for k, j := range pending {
		if i := target[k]; i >= 0 && claims[i] == 1 {
			of[i] = j
		} else {
			orphans = append(orphans, j)
		}
	}
	return of, orphans
}
