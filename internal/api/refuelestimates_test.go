package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"runsten/internal/core"
)

func (m *memRefuels) SetRefuelCountry(_ context.Context, acc, vehicle string, at time.Time, country string) error {
	if _, _, err := m.find(acc, vehicle, at); err != nil {
		return err
	}
	if m.countries == nil {
		m.countries = map[time.Time]string{}
	}
	m.countries[at.UTC()] = country
	return nil
}

// memFuelPrices tell 2 for a litre of petrol and 1.5 for one of diesel, in France and
// Luxembourg only, and nothing until out.
type memFuelPrices struct{ out bool }

func (p *memFuelPrices) Average(country string, kind core.FuelKind, currency string, at time.Time) (core.FuelAverage, core.EstimateGap) {
	switch {
	case !slices.Contains([]string{"FR", "LU"}, country) || currency != "EUR":
		return core.FuelAverage{}, core.GapPrice
	case !p.out:
		return core.FuelAverage{}, core.GapPending
	case kind == core.Diesel:
		return core.FuelAverage{Week: core.WeekOf(at), PerLitre: 1.5}, ""
	}
	return core.FuelAverage{Week: core.WeekOf(at), PerLitre: 2.00004}, ""
}

type estimateView struct {
	Country *struct {
		Code   string `json:"code"`
		Source string `json:"source"`
	} `json:"country"`
	Estimate *struct {
		AmountMinor   int64   `json:"amount_minor"`
		PricePerLitre float64 `json:"price_per_litre"`
		Fuel          string  `json:"fuel"`
	} `json:"estimate"`
	Gap *string `json:"estimate_gap"`
}

// estimateEnv is refuelEnv for a petrol plug-in hybrid whose evening refuel is at the
// address of work, in France, with the estimates on and no default country.
func estimateEnv(t *testing.T) (*env, *http.Cookie, *memFuelPrices) {
	t.Helper()
	e, c := refuelEnv(t)
	e.reader.current[car] = append(slices.Clone(e.reader.current[car]), core.Record{FetchedAt: h(7, 0), CheckedAt: h(7, 0), Snapshot: core.Snapshot{
		Covers: core.FieldModel, Powertrain: some(core.PlugInHybrid), FuelKind: some(core.Petrol),
	}})
	e.refuels.refuels[car][1].Position = some(work)
	prices := &memFuelPrices{out: true}
	e.server.FuelPrices, e.server.Addresses = prices, &memAddresses{}
	e.settings.estimates[account] = core.FuelEstimates{On: true}
	return e, c, prices
}

func TestRefuelEstimates(t *testing.T) {
	e, c, prices := estimateEnv(t)
	base := e.api.URL + "/api/v1/vehicles/" + car + "/refuels"
	_, body := get(t, noFollow(), base, c)
	golden(t, "refuels-estimates.json", body)
	if asked := e.server.Addresses.(*memAddresses).countries; !slices.Contains(asked, core.CellOf(work)) {
		t.Errorf("countries asked for: %v", asked)
	}

	read := func(t *testing.T, id string) estimateView {
		t.Helper()
		var v estimateView
		_, body := get(t, noFollow(), base+"/"+id, c)
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	// want is "source code", then the amount or the gap; "-" for what is null.
	check := func(t *testing.T, id, country string, amount int64, gap string) {
		t.Helper()
		v, gotCountry, gotAmount, gotGap := read(t, id), "-", int64(-1), "-"
		if v.Country != nil {
			gotCountry = v.Country.Source + " " + v.Country.Code
		}
		if v.Estimate != nil {
			gotAmount = v.Estimate.AmountMinor
		}
		if v.Gap != nil {
			gotGap = *v.Gap
		}
		if gotCountry != country || gotAmount != amount || gotGap != gap {
			t.Errorf("%s %d %s, want %s %d %s", gotCountry, gotAmount, gotGap, country, amount, gap)
		}
	}
	country := func(t *testing.T, method, id, body string) {
		t.Helper()
		typ, want := "", http.StatusNoContent
		if body != "" {
			typ, want = jsonType, http.StatusOK
		}
		if resp, got := do(t, noFollow(), method, base+"/"+id+"/country", typ, body, c); resp.status != want {
			t.Fatalf("%s: %d %s", method, resp.status, got)
		}
	}
	t.Run("the country: corrected, else the address's, else the default", func(t *testing.T) {
		check(t, eveningRefuel, "address FR", 11350, "-")
		check(t, lunchRefuel, "-", -1, "no_country")
		e.settings.estimates[account] = core.FuelEstimates{On: true, Country: "LU"}
		check(t, eveningRefuel, "address FR", 11350, "-")
		check(t, lunchRefuel, "default LU", 2500, "-")
		country(t, http.MethodPut, lunchRefuel, `{"country":"FR"}`)
		check(t, lunchRefuel, "entered FR", 2500, "-")
		country(t, http.MethodPut, eveningRefuel, `{"country":"CH"}`)
		check(t, eveningRefuel, "entered CH", -1, "no_price")
		country(t, http.MethodDelete, eveningRefuel, "")
		country(t, http.MethodDelete, eveningRefuel, "")
		check(t, eveningRefuel, "address FR", 11350, "-")
	})
	t.Run("a week not out yet is filled in once it is", func(t *testing.T) {
		prices.out = false
		check(t, eveningRefuel, "address FR", -1, "pending")
		prices.out = true
		check(t, eveningRefuel, "address FR", 11350, "-")
		e.server.FuelPrices = nil
		check(t, eveningRefuel, "address FR", -1, "pending")
		e.server.FuelPrices = prices
	})
	t.Run("an address still to come is no reason for the default", func(t *testing.T) {
		e.settings.estimates[account] = core.FuelEstimates{On: true, Country: "LU"}
		book := e.server.Addresses.(*memAddresses)
		defer func() { book.waiting, book.err = nil, nil }()
		known := villeurbanne
		defer func() { villeurbanne = known }()
		villeurbanne.Country = "" // as an address found before the countries were kept
		book.waiting = []core.GeoCell{core.CellOf(work)}
		check(t, eveningRefuel, "-", -1, "pending")
		book.waiting = nil
		check(t, eveningRefuel, "default LU", 11350, "-")
		book.err = errors.New("boom")
		check(t, eveningRefuel, "-", -1, "pending")
	})
	t.Run("an address found right after the read is no reason for it either", func(t *testing.T) {
		book := e.server.Addresses.(*memAddresses)
		book.waiting, book.answered = []core.GeoCell{core.CellOf(work)}, true
		check(t, eveningRefuel, "-", -1, "pending")
		check(t, eveningRefuel, "address FR", 11350, "-")
	})
	t.Run("an entered cost, even free, leaves none", func(t *testing.T) {
		for _, ready := range []bool{false, true} { // entered while waiting for the prices too
			prices.out = ready
			if resp, _ := do(t, noFollow(), http.MethodPut, base+"/"+eveningRefuel+"/cost", jsonType, `{"amount_minor":0,"litres":null,"note":null}`, c); resp.status != http.StatusOK {
				t.Fatal(resp.status)
			}
			check(t, eveningRefuel, "address FR", -1, "-")
		}
		if resp, _ := do(t, noFollow(), http.MethodDelete, base+"/"+eveningRefuel+"/cost", "", "", c); resp.status != http.StatusNoContent {
			t.Fatal(resp.status)
		}
		check(t, eveningRefuel, "address FR", 11350, "-")
	})
	t.Run("the vehicle's fuel", func(t *testing.T) {
		records := e.reader.current[car]
		defer func() { e.reader.current[car] = records }()
		for kind, want := range map[core.Value[core.FuelKind]]struct {
			amount int64
			gap    string
		}{some(core.Diesel): {8513, "-"}, {}: {-1, "no_price"}} {
			changed := slices.Clone(records)
			changed[len(changed)-1].Snapshot.FuelKind = kind
			e.reader.current[car] = changed
			check(t, eveningRefuel, "address FR", want.amount, want.gap)
		}
	})
	t.Run("the currency", func(t *testing.T) {
		defer func() { e.settings.currency[account] = eur }()
		country(t, http.MethodPut, lunchRefuel, `{"country":"FR"}`)
		nok, _ := core.CurrencyOf("NOK")
		e.settings.currency[account] = nok
		check(t, eveningRefuel, "address FR", -1, "no_currency")
		check(t, lunchRefuel, "entered FR", -1, "no_currency")
		delete(e.settings.currency, account)
		check(t, eveningRefuel, "address FR", -1, "-")
	})
	t.Run("off, or without the costs", func(t *testing.T) {
		e.server.Limits = &historyLimit{account: account, noCosts: true}
		check(t, eveningRefuel, "-", -1, "-")
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			if resp, _ := do(t, noFollow(), method, base+"/"+eveningRefuel+"/country", jsonType, `{"country":"FR"}`, c); resp.status != http.StatusForbidden {
				t.Errorf("%s: %d", method, resp.status)
			}
		}
		e.server.Limits = nil
		e.settings.estimates[account] = core.FuelEstimates{}
		check(t, eveningRefuel, "-", -1, "-")
	})
}

// The country of a refuel in a place does not depend on those read with it: another, just
// outside the place, asks for the address of the cell they share.
func TestRefuelInAPlaceSharesNoAddress(t *testing.T) {
	e, c, _ := estimateEnv(t)
	e.settings.estimates[account] = core.FuelEstimates{On: true, Country: "LU"}
	inside, outside := work, work
	inside.Lat -= 0.00004
	outside.Lat += 0.00004
	if core.CellOf(inside) != core.CellOf(outside) {
		t.Fatal("not the same cell")
	}
	station := core.Place{ID: placeID(1), Name: "Station", Position: inside, RadiusM: 5}
	e.settings.places[account] = []core.Place{station}
	refuels := e.refuels.refuels[car]
	refuels[1].Position = some(inside)
	book := e.server.Addresses.(*memAddresses)
	type item struct {
		ID string `json:"id"`
		estimateView
	}
	for _, tt := range []struct {
		name    string
		other   core.Value[core.Position]
		waiting []core.GeoCell
	}{
		{"alone", core.Value[core.Position]{}, nil},
		{"with one outside", some(outside), nil},
		{"with one outside, its address to come", some(outside), []core.GeoCell{core.CellOf(outside)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			refuels[0].Position, book.waiting = tt.other, tt.waiting
			_, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/refuels", c)
			var list struct {
				Items []item `json:"items"`
			}
			if err := json.Unmarshal([]byte(body), &list); err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(list.Items, func(r item) bool { return r.ID == eveningRefuel })
			if i < 0 {
				t.Fatal(body)
			}
			if got := list.Items[i].Country; got == nil || got.Code != "LU" || got.Source != "default" {
				t.Errorf("country: %+v", got)
			}
		})
	}
}

func TestRefuelCountryRefusals(t *testing.T) {
	e, c, _ := estimateEnv(t)
	base := e.api.URL + "/api/v1/vehicles/"
	const france = `{"country":"FR"}`
	for _, tt := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPut, car + "/refuels/" + eveningRefuel, `{"country":"France"}`, http.StatusBadRequest},
		{http.MethodPut, car + "/refuels/" + eveningRefuel, `{"country":null}`, http.StatusBadRequest},
		{http.MethodPut, car + "/refuels/2020-01-01T00:00:00.000000Z", france, http.StatusNotFound},
		{http.MethodPut, car + "/refuels/teslamate:1", france, http.StatusNotFound},
		{http.MethodPut, foreign + "/refuels/" + eveningRefuel, france, http.StatusNotFound},
		{http.MethodDelete, car + "/refuels/2020-01-01T00:00:00.000000Z", "", http.StatusNotFound},
	} {
		typ := ""
		if tt.body != "" {
			typ = jsonType
		}
		if resp, body := do(t, noFollow(), tt.method, base+tt.path+"/country", typ, tt.body, c); resp.status != tt.want {
			t.Errorf("%s %s %s: %d %s", tt.method, tt.path, tt.body, resp.status, body)
		}
	}
	if resp, _ := do(t, noFollow(), http.MethodPut, base+car+"/refuels/"+eveningRefuel+"/country", "text/plain", france, c); resp.status != http.StatusUnsupportedMediaType {
		t.Errorf("no JSON: %d", resp.status)
	}
	e.refuels.err = errors.New("boom")
	for method, body := range map[string]string{http.MethodPut: france, http.MethodDelete: ""} {
		if resp, got := do(t, noFollow(), method, base+car+"/refuels/"+eveningRefuel+"/country", jsonType, body, c); resp.status != http.StatusInternalServerError || strings.Contains(got, "boom") {
			t.Errorf("%s with a failing store: %d %s", method, resp.status, got)
		}
	}
}

// A refuel the account's history hides keeps its country.
func TestRefuelCountryHidden(t *testing.T) {
	e, c, _ := estimateEnv(t)
	u := e.api.URL + "/api/v1/vehicles/" + car + "/refuels/" + lunchRefuel + "/country"
	if resp, body := do(t, noFollow(), http.MethodPut, u, jsonType, `{"country":"LU"}`, c); resp.status != http.StatusOK {
		t.Fatalf("put before the limit: %d %s", resp.status, body)
	}
	e.server.Limits = &historyLimit{account: account, from: h(16, 0)}
	for method, body := range map[string]string{http.MethodPut: `{"country":"FR"}`, http.MethodDelete: ""} {
		resp, got := do(t, noFollow(), method, u, jsonType, body, c)
		if resp.status != http.StatusNotFound {
			t.Errorf("%s: %d %s", method, resp.status, got)
		}
		if kept := e.refuels.countries[h(12, 30).UTC()]; kept != "LU" {
			t.Errorf("%s: country %q, want LU", method, kept)
		}
	}
}

// The statistics add the estimates to the entered costs, tell their part, and count the
// refuels that have neither.
func TestStatsEstimates(t *testing.T) {
	e, c, prices := estimateEnv(t)
	e.clk.Advance(18 * time.Hour)
	u := e.api.URL + "/api/v1/vehicles/" + car
	read := func(query string) refuelStatsJSON {
		t.Helper()
		var s struct {
			Totals struct {
				Refuels refuelStatsJSON `json:"refuels"`
			} `json:"totals"`
		}
		_, body := get(t, noFollow(), u+"/stats"+query, c)
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatal(err)
		}
		return s.Totals.Refuels
	}
	check := func(name string, cost, estimated int64, estimates, unknown int) {
		t.Helper()
		got := read("")
		want := refuelStatsJSON{
			Count: 2, Litres: got.Litres, Cost: costSumJSON{cost, cost}, CostUnknown: unknown,
			CostEstimated: estimatedCostsJSON{Count: estimates, AmountMinor: estimated},
		}
		if got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	check("one without a country", 11350, 11350, 1, 1)
	e.settings.estimates[account] = core.FuelEstimates{On: true, Country: "FR"}
	check("both estimated", 13850, 13850, 2, 0)
	if resp, _ := do(t, noFollow(), http.MethodPut, u+"/refuels/"+lunchRefuel+"/cost", jsonType, `{"amount_minor":3000,"litres":null,"note":null}`, c); resp.status != http.StatusOK {
		t.Fatal(resp.status)
	}
	check("one entered", 14350, 11350, 1, 0)
	prices.out = false
	check("one entered, the other pending", 3000, 0, 0, 1)
	prices.out = true
	delete(e.settings.currency, account)
	check("no currency", 0, 0, 0, 2)
	e.settings.currency[account] = eur
	e.settings.estimates[account] = core.FuelEstimates{}
	check("off", 3000, 0, 0, 1)

	// Only the refuels of the period have their countries asked for.
	e.settings.estimates[account] = core.FuelEstimates{On: true}
	book := e.server.Addresses.(*memAddresses)
	book.countries = nil
	if got := read("?to=2026-09-28T14:00:00Z"); got.Count != 1 || len(book.countries) != 0 {
		t.Errorf("%+v, countries asked for: %v", got, book.countries)
	}
}
