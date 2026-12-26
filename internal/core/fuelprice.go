package core

import (
	"math"
	"slices"
	"time"
)

// FuelEstimates is what an account chose of the estimated costs of its refuels: none
// unless On.
type FuelEstimates struct {
	On bool
	// Country, one of FuelCountries, is that of the refuels whose own is not known; empty
	// for none, which leaves those without an estimate.
	Country string
}

// fuelCountries are the countries whose average pump prices are known, by their ISO 3166-1
// alpha-2 codes: those of the European Union, whose Commission publishes them.
var fuelCountries = []string{
	"AT", "BE", "BG", "CY", "CZ", "DE", "DK", "EE", "ES", "FI", "FR", "GR", "HR", "HU",
	"IE", "IT", "LT", "LU", "LV", "MT", "NL", "PL", "PT", "RO", "SE", "SI", "SK",
}

// FuelCountries returns the countries whose average pump prices are known, sorted.
func FuelCountries() []string { return slices.Clone(fuelCountries) }

// fuelCurrencies are the accepted currencies the averages are known in.
var fuelCurrencies = []string{"CZK", "DKK", "EUR", "PLN", "RON", "SEK"}

// FuelCurrencies returns the accepted currencies the average pump prices are known in,
// sorted.
func FuelCurrencies() []string { return slices.Clone(fuelCurrencies) }

// WeekOf returns the week of t, as the average prices name theirs: its Monday, at midnight
// UTC.
func WeekOf(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day()-(int(t.Weekday())+6)%7, 0, 0, 0, 0, time.UTC)
}

// FuelAverage is the average price of a litre at the pumps of a country, taxes included.
type FuelAverage struct {
	Week     time.Time // as WeekOf gives it
	PerLitre float64   // in major units of the currency it was asked in
}

// EstimateGap is why a refuel without an entered cost has no estimate either.
type EstimateGap string

// Gaps of an estimate.
const (
	// GapPending: its country is still being asked for, or the average prices of its week
	// are not out or not read yet.
	GapPending EstimateGap = "pending"
	// GapCountry: nothing tells the country.
	GapCountry EstimateGap = "no_country"
	// GapCurrency: no average is known in the account's currency, whatever the refuel.
	GapCurrency EstimateGap = "no_currency"
	// GapPrice: no average is known for its country, fuel or week.
	GapPrice EstimateGap = "no_price"
)

// RefuelEstimate is what a refuel cost by estimate.
type RefuelEstimate struct {
	AmountMinor int64
	Average     FuelAverage // what a litre is taken to have cost
}

// Estimate is what r cost at the average price of a litre a, in c: its own litres, those
// of a receipt being entered with what was paid.
func (r Refuel) Estimate(a FuelAverage, c Currency) RefuelEstimate {
	return RefuelEstimate{AmountMinor: int64(math.Round(a.PerLitre * r.Litres() * math.Pow10(c.MinorDigits))), Average: a}
}

// RefuelCountry is the country the user corrected for a refuel, named as a RefuelCost
// names its own.
type RefuelCountry struct {
	RefuelDetectedAt          time.Time
	WindowAfter, WindowBefore time.Time
	Country                   string // ISO 3166-1 alpha-2
}

// AttachRefuelCountries finds the refuel of each corrected country, as AttachRefuelCosts
// that of a cost: entered[of[i]] is that of refuels[i], -1 for none.
func AttachRefuelCountries(refuels []Refuel, entered []RefuelCountry) (of []int) {
	of, _ = attachToRefuels(refuels, len(entered), func(j int) (time.Time, Bounds) {
		return entered[j].RefuelDetectedAt, Bounds{entered[j].WindowAfter, entered[j].WindowBefore}
	})
	return of
}
