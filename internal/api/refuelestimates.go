package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
)

// FuelPrices are the average pump prices of the countries (core.FuelCountries).
type FuelPrices interface {
	// Average gives the average price of a litre in the country over the week of at, in the
	// currency; or else why it is not known, the average then being none.
	Average(country string, kind core.FuelKind, currency string, at time.Time) (core.FuelAverage, core.EstimateGap)
}

// refuelCountrySourceJSON is where the country of a refuel comes from.
type refuelCountrySourceJSON string

const (
	countryEntered refuelCountrySourceJSON = "entered"
	countryAddress refuelCountrySourceJSON = "address"
	countryDefault refuelCountrySourceJSON = "default"
)

// Schema lists the sources.
func (refuelCountrySourceJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(countryEntered, countryAddress, countryDefault)
}

type refuelCountryJSON struct {
	Code   string                  `json:"code" pattern:"^[A-Z]{2}$" doc:"ISO 3166-1 alpha-2." example:"SE"`
	Source refuelCountrySourceJSON `json:"source" doc:"entered: the user corrected it (PUT /vehicles/{vehicle}/refuels/{id}/country). address: that of position, from the instance's reverse geocoder. default: the account's default_country, neither being known."`
}

// fuelKindJSON is what an engine burns.
type fuelKindJSON string

// Schema lists the fuels.
func (fuelKindJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(fuelKindJSON(core.Petrol), fuelKindJSON(core.Diesel))
}

type estimateGapJSON string

// Schema lists the gaps.
func (estimateGapJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(estimateGapJSON(core.GapPending), estimateGapJSON(core.GapCurrency), estimateGapJSON(core.GapCountry), estimateGapJSON(core.GapPrice))
}

type refuelEstimateJSON struct {
	Currency      currencyCodeJSON `json:"currency" doc:"The account's currency, the unit of amount_minor."`
	AmountMinor   int64            `json:"amount_minor" minimum:"0" doc:"litres at price_per_litre, in minor units of the currency (cents)."`
	PricePerLitre float64          `json:"price_per_litre" minimum:"0" doc:"The average price of a litre of fuel in country over week, in major units of the currency (euros), taxes included, to 4 decimals. Not the station's."`
	Fuel          fuelKindJSON     `json:"fuel" doc:"petrol: Euro-super 95. diesel: automotive gas oil."`
	Week          time.Time        `json:"week" pattern:"Z$" doc:"The Monday of the week of filled.before, whose price and exchange rate these are."`
}

// pricedRefuel is a refuel with what its estimate takes and gives.
type pricedRefuel struct {
	country  null[refuelCountryJSON]
	estimate core.Value[core.RefuelEstimate]
	gap      core.EstimateGap // why there is no estimate; empty when none was to be
}

// priceRefuels gives the country and the estimate of the refuels at the indexes of h, whose
// addresses book holds: nothing while the account has the estimates off. One with an
// entered cost, and without the account's currency, has no estimate to make.
func (s *Server) priceRefuels(h RefuelHistory, kind core.Value[core.FuelKind], book countryBook, indexes []int) []pricedRefuel {
	out := make([]pricedRefuel, len(indexes))
	if !h.Estimates.On {
		return out
	}
	for i, k := range indexes {
		r, p := h.Refuels[k], &out[i]
		c, waiting := refuelCountryJSON{h.Countries[k], countryEntered}, false
		if c.Code == "" {
			c.Source = countryAddress
			c.Code, waiting = book.country(r.Position, h.Places)
		}
		if c.Code == "" && !waiting {
			c = refuelCountryJSON{h.Estimates.Country, countryDefault}
		}
		if c.Code != "" {
			p.country = known(c)
		}
		switch {
		case h.Costs[k].OK || !h.Currency.OK:
		case !slices.Contains(core.FuelCurrencies(), h.Currency.V.Code): // no country would change it
			p.gap = core.GapCurrency
		case waiting:
			p.gap = core.GapPending
		case c.Code == "":
			p.gap = core.GapCountry
		case !kind.OK:
			p.gap = core.GapPrice
		case s.FuelPrices == nil:
			p.gap = core.GapPending
		default:
			var a core.FuelAverage
			if a, p.gap = s.FuelPrices.Average(c.Code, kind.V, h.Currency.V.Code, r.Dated()); p.gap == "" {
				p.estimate = core.Value[core.RefuelEstimate]{V: r.Estimate(a, h.Currency.V), OK: true}
			}
		}
	}
	return out
}

// refuelEstimates gives what each refuel of h dated in [from, to) cost by estimate, while
// no cost is entered for it.
func (s *Server) refuelEstimates(ctx context.Context, h RefuelHistory, kind core.Value[core.FuelKind], from, to time.Time) []core.Value[core.RefuelEstimate] {
	out := make([]core.Value[core.RefuelEstimate], len(h.Refuels))
	if !h.Estimates.On || !h.Currency.OK {
		return out
	}
	var indexes []int
	for i, r := range h.Refuels {
		if d := r.Dated(); !h.Costs[i].OK && !d.Before(from) && d.Before(to) {
			indexes = append(indexes, i)
		}
	}
	for i, p := range s.priceRefuels(h, kind, s.refuelAddresses(ctx, h, indexes), indexes) {
		out[indexes[i]] = p.estimate
	}
	return out
}

// refuelAddresses reads the addresses of the refuels at the indexes of h, with their
// countries while the estimates take them.
func (s *Server) refuelAddresses(ctx context.Context, h RefuelHistory, indexes []int) countryBook {
	positions := make([]core.Value[core.Position], len(indexes))
	for i, k := range indexes {
		positions[i] = h.Refuels[k].Position
	}
	if !h.Estimates.On {
		return countryBook{addressBook: s.addresses(ctx, h.Places, positions...)}
	}
	cells := s.addressCells(h.Places, positions...)
	if len(cells) == 0 {
		return countryBook{}
	}
	book, waiting, err := s.Addresses.AddressCountries(ctx, sessionFrom(ctx).AccountID, cells)
	if err != nil {
		s.Log.WarnContext(ctx, "addresses not read", "error", err)
		return countryBook{waiting: cells} // rather than the default country for a refuel that may have its own
	}
	return countryBook{addressBook: book, waiting: waiting}
}

// countryBook is an addressBook with the cells whose country is still being asked for.
type countryBook struct {
	addressBook
	waiting []core.GeoCell
}

// country is the country of a position, as its address tells it: empty when unknown, for
// now only when waiting. One in a place has no address, even when b holds the one of a
// position outside it in the same cell: else what is read with it would change its country.
func (b countryBook) country(p core.Value[core.Position], places []core.Place) (code string, waiting bool) {
	if !p.OK {
		return "", false
	}
	if _, at := core.PlaceAt(p.V, places); at {
		return "", false
	}
	c := core.CellOf(p.V)
	return b.addressBook[c].Country, slices.Contains(b.waiting, c)
}

// fuelKind reads the vehicle's fuel, which only the estimates need.
func (s *Server) fuelKind(ctx context.Context, v Vehicle, h RefuelHistory) (core.Value[core.FuelKind], error) {
	if !h.Estimates.On {
		return core.Value[core.FuelKind]{}, nil
	}
	m, err := s.modelNow(ctx, v)
	if err != nil {
		return core.Value[core.FuelKind]{}, s.internal("vehicle model not read", err)
	}
	return m.FuelKind, nil
}

func refuelEstimateOf(e core.RefuelEstimate, kind core.FuelKind, c core.Currency) refuelEstimateJSON {
	return refuelEstimateJSON{
		Currency: currencyCodeJSON(c.Code), AmountMinor: e.AmountMinor, PricePerLitre: math.Round(e.Average.PerLitre*1e4) / 1e4,
		Fuel: fuelKindJSON(kind), Week: e.Average.Week,
	}
}

// enteredCountryJSON is the body of a refuel's corrected country.
type enteredCountryJSON struct {
	Country string `json:"country" pattern:"^[A-Z]{2}$" doc:"ISO 3166-1 alpha-2. One outside the settings' fuel_estimates.countries leaves the refuel without an estimate." example:"LU"`
}

type refuelCountryInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	ID      string `path:"id" doc:"The refuel ID." example:"2026-12-24T12:25:54.000000Z"`
	Body    enteredCountryJSON
}

func (s *Server) putRefuelCountry(ctx context.Context, in *refuelCountryInput) (*body[refuelJSON], error) {
	v, at, err := s.setRefuelCountry(ctx, in.Vehicle, in.ID, in.Body.Country)
	if err != nil {
		return nil, err
	}
	return s.refuelAt(ctx, v, at)
}

func (s *Server) deleteRefuelCountry(ctx context.Context, in *refuelCostDelete) (*struct{}, error) {
	if _, _, err := s.setRefuelCountry(ctx, in.Vehicle, in.ID, ""); err != nil {
		return nil, err
	}
	return &struct{}{}, nil
}

func (s *Server) setRefuelCountry(ctx context.Context, vehicle, id, country string) (Vehicle, time.Time, error) {
	v, err := s.accountVehicle(ctx, vehicle)
	if err != nil {
		return v, time.Time{}, err
	}
	at, err := refuelTime(id)
	if err != nil {
		return v, at, err
	}
	if _, _, err := s.findRefuel(ctx, v.ID, at); err != nil {
		return v, at, err
	}
	switch err := s.Refuels.SetRefuelCountry(ctx, sessionFrom(ctx).AccountID, v.ID, at, country); {
	case errors.Is(err, ErrNotFound):
		return v, at, apiError(http.StatusNotFound, codeNotFound, "no such refuel")
	case err != nil:
		return v, at, s.internal("refuel country not set", err)
	}
	return v, at, nil
}
