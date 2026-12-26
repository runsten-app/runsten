package core

import (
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
	// GapPending: the average prices of its week are not out, or not read yet.
	GapPending EstimateGap = "pending"
	// GapCountry: nothing tells the country.
	GapCountry EstimateGap = "no_country"
	// GapPrice: no average is known for its country, fuel, currency or week.
	GapPrice EstimateGap = "no_price"
)
