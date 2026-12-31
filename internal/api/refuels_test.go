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

// memRefuels is an in-memory Refuels, over the vehicles of reader.
type memRefuels struct {
	reader   *memReader
	settings *memSettings
	refuels  map[string][]core.Refuel // by vehicle, oldest first
	entered  []EnteredRefuelCost
	next     int // of the entered costs' IDs
	err      error

	countries map[time.Time]string // corrected, by detection
}

func (m *memRefuels) costsOf(vehicle string) []core.RefuelCost {
	var out []core.RefuelCost
	for _, e := range m.entered {
		if e.VehicleID == vehicle {
			out = append(out, e.RefuelCost)
		}
	}
	return out
}

func (m *memRefuels) Refuels(ctx context.Context, acc, vehicle string) (RefuelHistory, error) {
	h := RefuelHistory{Refuels: m.refuels[vehicle]}
	h.Costs, h.Orphans = core.AttachRefuelCosts(h.Refuels, m.costsOf(vehicle))
	h.Currency, _ = m.settings.Currency(ctx, acc)
	h.Places, _ = m.settings.Places(ctx, acc)
	h.Estimates, _ = m.settings.FuelEstimates(ctx, acc)
	for _, r := range h.Refuels {
		h.Countries = append(h.Countries, m.countries[r.DetectedAt.UTC()])
	}
	return h, m.err
}

// find returns the refuel detected at at, and the index in m.entered of its cost, or -1.
func (m *memRefuels) find(acc, vehicle string, at time.Time) (core.Refuel, int, error) {
	refuels := m.refuels[vehicle]
	i := slices.IndexFunc(refuels, func(r core.Refuel) bool { return r.DetectedAt.Equal(at) })
	switch {
	case m.err != nil:
		return core.Refuel{}, -1, m.err
	case i < 0 || m.reader.accountOf(vehicle) != acc:
		return core.Refuel{}, -1, ErrNotFound
	}
	attached, _ := core.AttachRefuelCosts(refuels, m.costsOf(vehicle))
	return refuels[i], slices.IndexFunc(m.entered, func(e EnteredRefuelCost) bool {
		return attached[i].OK && e.VehicleID == vehicle && e.RefuelCost == attached[i].V
	}), nil
}

func (m *memRefuels) SetRefuelCost(_ context.Context, acc, vehicle string, e core.RefuelCost) error {
	r, k, err := m.find(acc, vehicle, e.RefuelDetectedAt)
	if err != nil {
		return err
	}
	e.WindowAfter, e.WindowBefore = r.Window().After, r.Window().Before
	if k >= 0 {
		m.entered[k].RefuelCost = e
		return nil
	}
	m.next++
	m.entered = append(m.entered, EnteredRefuelCost{ID: costID(m.next), VehicleID: vehicle, EnteredAt: t0, RefuelCost: e})
	return nil
}

func (m *memRefuels) DeleteRefuelCost(_ context.Context, acc, vehicle string, at time.Time) error {
	_, k, err := m.find(acc, vehicle, at)
	switch {
	case err != nil:
		return err
	case k < 0:
		return ErrNotFound
	}
	m.entered = slices.Delete(m.entered, k, k+1)
	return nil
}

func (m *memRefuels) OrphanRefuelCosts(_ context.Context, acc string) ([]EnteredRefuelCost, error) {
	var out []EnteredRefuelCost
	for _, e := range m.entered {
		_, orphans := core.AttachRefuelCosts(m.refuels[e.VehicleID], m.costsOf(e.VehicleID))
		if m.reader.accountOf(e.VehicleID) == acc && slices.Contains(orphans, e.RefuelCost) {
			out = append(out, e)
		}
	}
	return out, m.err
}

// costOf is the index in m.entered of the account's cost id, or -1.
func (m *memRefuels) costOf(acc, id string) int {
	return slices.IndexFunc(m.entered, func(e EnteredRefuelCost) bool { return e.ID == id && m.reader.accountOf(e.VehicleID) == acc })
}

func (m *memRefuels) AttachRefuelCost(_ context.Context, acc, id, vehicle string, at time.Time) error {
	k := m.costOf(acc, id)
	r, taken, err := m.find(acc, vehicle, at)
	switch {
	case err != nil:
		return err
	case k < 0:
		return ErrNotFound
	case taken >= 0 && taken != k:
		return ErrRefuelHasCost
	}
	e := &m.entered[k]
	e.VehicleID, e.RefuelDetectedAt, e.WindowAfter, e.WindowBefore = vehicle, r.DetectedAt, r.Window().After, r.Window().Before
	return nil
}

func (m *memRefuels) DeleteEnteredRefuelCost(_ context.Context, acc, id string) error {
	k := m.costOf(acc, id)
	switch {
	case m.err != nil:
		return m.err
	case k < 0:
		return ErrNotFound
	}
	m.entered = slices.Delete(m.entered, k, k+1)
	return nil
}

const (
	lunchRefuel   = "2026-09-28T12:30:00.000000Z"
	eveningRefuel = "2026-09-28T17:00:00.000000Z"
)

// refuelEnv is readerEnv with two refuels of car: one at an unknown stop at midday, its
// burned litres unknown, and one in the evening at home.
func refuelEnv(t *testing.T) (*env, *http.Cookie) {
	t.Helper()
	e, c := readerEnv(t)
	volvo := []string{"volvo"}
	e.refuels.refuels[car] = []core.Refuel{
		{
			DetectedAt: h(12, 30), Filled: core.Bounds{After: h(10, 0), Before: h(12, 15)}, Sources: volvo,
			LevelBeforeL: 20, LevelAfterL: 32.5,
		},
		{
			DetectedAt: h(17, 0), Filled: core.Bounds{After: h(15, 0), Before: h(15, 5)}, Sources: volvo,
			LevelBeforeL: 14, LevelAfterL: 65.5, BurnedL: some(5.25), OdometerKm: some(12432.0),
			Position: some(e.settings.places[account][0].Position),
		},
	}
	return e, c
}

type refuelView struct {
	ID     string  `json:"id"`
	Litres float64 `json:"litres"`
	Place  *struct {
		Name string `json:"name"`
	} `json:"place"`
	Cost *struct {
		AmountMinor int64    `json:"amount_minor"`
		Litres      *float64 `json:"litres"`
		Note        *string  `json:"note"`
	} `json:"cost"`
}

func readRefuel(t *testing.T, body string) refuelView {
	t.Helper()
	var r refuelView
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return r
}

const refuelBody = `{"amount_minor":98750,"litres":56.12,"note":"OK, pump 3"}`

func TestRefuelsJSON(t *testing.T) {
	e, c := refuelEnv(t)
	base := e.api.URL + "/api/v1/vehicles/" + car + "/refuels"
	resp, body := get(t, noFollow(), base, c)
	if resp.status != http.StatusOK {
		t.Fatalf("list: %d %s", resp.status, body)
	}
	golden(t, "refuels.json", body)
	if _, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+parked+"/refuels", c); body != `{"items":[],"next_cursor":null}`+"\n" {
		t.Errorf("without a refuel: %s", body)
	}
	if _, body := get(t, noFollow(), base+"/"+eveningRefuel, c); readRefuel(t, body).Litres != 56.75 || readRefuel(t, body).Place == nil {
		t.Errorf("evening refuel: %s", body)
	}

	ids := func(t *testing.T, query string) (out []string, next *string) {
		t.Helper()
		resp, body := get(t, noFollow(), base+"?"+query, c)
		var p struct {
			Items      []refuelView `json:"items"`
			NextCursor *string      `json:"next_cursor"`
		}
		if err := json.Unmarshal([]byte(body), &p); err != nil || resp.status != http.StatusOK {
			t.Fatalf("%s: %d %s", query, resp.status, body)
		}
		for _, r := range p.Items {
			out = append(out, r.ID)
		}
		return out, p.NextCursor
	}
	t.Run("pages, newest first", func(t *testing.T) {
		first, next := ids(t, "limit=1")
		if !slices.Equal(first, []string{eveningRefuel}) || next == nil {
			t.Fatalf("first page %v, next %v", first, next)
		}
		if second, next := ids(t, "limit=1&cursor="+*next); !slices.Equal(second, []string{lunchRefuel}) || next != nil {
			t.Errorf("second page %v, next %v", second, next)
		}
	})
	t.Run("a period keeps the refuels that may have happened in it", func(t *testing.T) {
		for query, want := range map[string][]string{
			"from=2026-09-28T12:15:00Z": {eveningRefuel, lunchRefuel}, // dated at it
			"from=2026-09-28T12:15:01Z": {eveningRefuel},
			"to=2026-09-28T15:00:00Z":   {lunchRefuel},
			"to=2026-09-28T15:00:01Z":   {eveningRefuel, lunchRefuel},
			"to=2026-09-28T10:00:00Z":   nil,
		} {
			if got, _ := ids(t, query); !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", query, got, want)
			}
		}
	})
	t.Run("a malformed period", func(t *testing.T) {
		resp, body := get(t, noFollow(), base+"?from=yesterday", c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("status %d", resp.status)
		}
		wantError(t, body, codeInvalidParameter)
	})
	t.Run("not found", func(t *testing.T) {
		for _, id := range []string{"2026-09-28T17:00:01Z", "yesterday", "aximote:1"} {
			resp, body := get(t, noFollow(), base+"/"+id, c)
			if resp.status != http.StatusNotFound {
				t.Errorf("%s: %d", id, resp.status)
			}
			wantError(t, body, codeNotFound)
		}
	})
	t.Run("the account's limits", func(t *testing.T) {
		defer func() { e.server.Limits, e.refuels.entered = nil, nil }()
		if resp, body := do(t, noFollow(), http.MethodPut, base+"/"+eveningRefuel+"/cost", jsonType, refuelBody, c); resp.status != http.StatusOK {
			t.Fatalf("put: %d %s", resp.status, body)
		}
		e.server.Limits = &historyLimit{account: account, from: h(14, 0), noCosts: true}
		if got, _ := ids(t, ""); !slices.Equal(got, []string{eveningRefuel}) {
			t.Errorf("list: %v", got)
		}
		if resp, _ := get(t, noFollow(), base+"/"+lunchRefuel, c); resp.status != http.StatusNotFound {
			t.Errorf("hidden refuel: %d", resp.status)
		}
		if _, body := get(t, noFollow(), base+"/"+eveningRefuel, c); readRefuel(t, body).Cost != nil {
			t.Errorf("a cost shown: %s", body)
		}
		for _, r := range []struct{ method, path, body string }{
			{http.MethodPut, "/vehicles/" + car + "/refuels/" + eveningRefuel + "/cost", refuelBody},
			{http.MethodDelete, "/vehicles/" + car + "/refuels/" + eveningRefuel + "/cost", ""},
			{http.MethodGet, "/refuel-costs/orphans", ""},
		} {
			typ := ""
			if r.body != "" {
				typ = jsonType
			}
			resp, body := do(t, noFollow(), r.method, e.api.URL+"/api/v1"+r.path, typ, r.body, c)
			if resp.status != http.StatusForbidden {
				t.Errorf("%s %s: %d", r.method, r.path, resp.status)
			}
			wantError(t, body, codeFeatureUnavailable)
		}
	})
}

func TestRefuelCostJSON(t *testing.T) {
	e, c := refuelEnv(t)
	logs := logged(e)
	base := e.api.URL + "/api/v1/vehicles/" + car + "/refuels/"
	put := func(id, body string) (reply, string) {
		t.Helper()
		return do(t, noFollow(), http.MethodPut, base+id+"/cost", jsonType, body, c)
	}
	resp, body := put(eveningRefuel, refuelBody)
	if resp.status != http.StatusOK {
		t.Fatalf("put: %d %s", resp.status, body)
	}
	golden(t, "refuel-cost.json", body)
	if _, got := get(t, noFollow(), base+eveningRefuel, c); got != body {
		t.Errorf("GET = %s, want %s", got, body)
	}
	t.Run("without a currency, no cost", func(t *testing.T) {
		delete(e.settings.currency, account)
		defer func() { e.settings.currency[account] = eur }()
		if _, body := get(t, noFollow(), base+eveningRefuel, c); readRefuel(t, body).Cost != nil {
			t.Errorf("refuel: %s", body)
		}
	})
	t.Run("entered again: replaced, 0 is free", func(t *testing.T) {
		resp, body := put(eveningRefuel, `{"amount_minor":0,"litres":null,"note":""}`)
		if r := readRefuel(t, body); resp.status != http.StatusOK || r.Cost == nil || r.Cost.AmountMinor != 0 || r.Cost.Litres != nil ||
			r.Cost.Note != nil || len(e.refuels.entered) != 1 {
			t.Errorf("put: %d %s", resp.status, body)
		}
	})
	t.Run("refused", func(t *testing.T) {
		for body, code := range map[string]errorCode{
			`{"amount_minor":-1,"litres":null,"note":null}`:         codeInvalidBody,
			`{"amount_minor":1000000001,"litres":null,"note":null}`: codeInvalidBody,
			`{"amount_minor":1,"litres":0,"note":null}`:             codeInvalidBody,
			`{"amount_minor":1,"litres":501,"note":null}`:           codeInvalidBody,
			`{"litres":1,"note":null}`:                              codeInvalidBody,
		} {
			resp, got := put(eveningRefuel, body)
			if resp.status != http.StatusBadRequest {
				t.Errorf("%s: %d", body, resp.status)
			}
			wantError(t, got, code)
		}
		if resp, _ := put("2026-09-28T17:00:01Z", refuelBody); resp.status != http.StatusNotFound {
			t.Errorf("unknown refuel: %d", resp.status)
		}
		resp, got := do(t, noFollow(), http.MethodPut, base+eveningRefuel+"/cost", "", refuelBody, c)
		if resp.status != http.StatusUnsupportedMediaType {
			t.Errorf("no content type: %d", resp.status)
		}
		wantError(t, got, codeUnsupportedMediaType)
	})
	t.Run("deleted", func(t *testing.T) {
		for _, want := range []int{http.StatusNoContent, http.StatusNotFound} {
			if resp, body := do(t, noFollow(), http.MethodDelete, base+eveningRefuel+"/cost", "", "", c); resp.status != want {
				t.Errorf("delete: %d %s, want %d", resp.status, body, want)
			}
		}
	})
	if strings.Contains(logs.String(), "pump 3") {
		t.Errorf("a note reached the log:\n%s", logs)
	}
}

func TestRefuelOrphansJSON(t *testing.T) {
	e, c := refuelEnv(t)
	e.refuels.entered = []EnteredRefuelCost{
		{ID: costID(9), VehicleID: car, EnteredAt: t0, RefuelCost: core.RefuelCost{
			RefuelDetectedAt: h(20, 0), WindowAfter: h(19, 0), WindowBefore: h(20, 0), AmountMinor: 4200, Litres: some(30.0), Note: "Tank & Rast",
		}},
		{ID: costID(8), VehicleID: foreign, EnteredAt: t0, RefuelCost: core.RefuelCost{RefuelDetectedAt: h(1, 0), AmountMinor: 5}},
	}
	u := e.api.URL + "/api/v1/refuel-costs/orphans"
	attach := func(id, vehicle, refuel string) (reply, string) {
		t.Helper()
		return do(t, noFollow(), http.MethodPut, u+"/"+id+"/refuel", jsonType, `{"vehicle":"`+vehicle+`","refuel":"`+refuel+`"}`, c)
	}
	_, body := get(t, noFollow(), u, c)
	golden(t, "refuel-orphans.json", body)
	for _, tt := range []struct{ name, id, vehicle, refuel string }{
		{"another account's cost", costID(8), car, eveningRefuel},
		{"malformed cost ID", "not-a-uuid", car, eveningRefuel},
		{"another account's vehicle", costID(9), foreign, eveningRefuel},
		{"unknown refuel", costID(9), car, "2026-09-28T17:00:01Z"},
		{"malformed refuel", costID(9), car, "yesterday"},
	} {
		if resp, body := attach(tt.id, tt.vehicle, tt.refuel); resp.status != http.StatusNotFound {
			t.Errorf("%s: %d %s", tt.name, resp.status, body)
		}
	}
	for typ, want := range map[string]int{jsonType: http.StatusBadRequest, "": http.StatusUnsupportedMediaType} {
		if resp, body := do(t, noFollow(), http.MethodPut, u+"/"+costID(9)+"/refuel", typ, `{"vehicle":"`+car+`"}`, c); resp.status != want {
			t.Errorf("a field missing, content type %q: %d %s", typ, resp.status, body)
		}
	}
	if resp, body := attach(costID(9), car, eveningRefuel); resp.status != http.StatusOK || readRefuel(t, body).Cost == nil {
		t.Errorf("attach: %d %s", resp.status, body)
	}
	if _, body := get(t, noFollow(), u, c); body != `{"items":[]}`+"\n" {
		t.Errorf("orphans after attaching: %s", body)
	}
	e.refuels.entered = append(e.refuels.entered, EnteredRefuelCost{ID: costID(3), VehicleID: car, RefuelCost: core.RefuelCost{
		RefuelDetectedAt: h(23, 0), WindowAfter: h(22, 0), WindowBefore: h(23, 0),
	}})
	resp, body := attach(costID(3), car, eveningRefuel)
	if resp.status != http.StatusConflict {
		t.Errorf("attach to a refuel with a cost: %d %s", resp.status, body)
	}
	wantError(t, body, codeRefuelHasCost)
	for _, tt := range []struct {
		id     string
		status int
	}{
		{costID(3), http.StatusNoContent},
		{costID(3), http.StatusNotFound},
		{costID(8), http.StatusNotFound},
		{"not-a-uuid", http.StatusNotFound},
		{costID(9), http.StatusNoContent},
	} {
		if resp, body := do(t, noFollow(), http.MethodDelete, u+"/"+tt.id, "", "", c); resp.status != tt.status {
			t.Errorf("delete %s: %d %s", tt.id, resp.status, body)
		}
	}
}

// A refuel the account's history hides is not found, and no request changes its cost.
func TestRefuelCostHidden(t *testing.T) {
	e, c := refuelEnv(t)
	base := e.api.URL + "/api/v1"
	lunch := base + "/vehicles/" + car + "/refuels/" + lunchRefuel + "/cost"
	if resp, body := do(t, noFollow(), http.MethodPut, lunch, jsonType, refuelBody, c); resp.status != http.StatusOK {
		t.Fatalf("put before the limit: %d %s", resp.status, body)
	}
	orphan := EnteredRefuelCost{ID: costID(9), VehicleID: car, EnteredAt: t0, RefuelCost: core.RefuelCost{
		RefuelDetectedAt: h(20, 0), WindowAfter: h(19, 0), WindowBefore: h(20, 0), AmountMinor: 4200,
	}}
	attach := `{"vehicle":"` + car + `","refuel":"` + lunchRefuel + `"}`
	e.server.Limits = &historyLimit{account: account, from: h(16, 0)}
	entered := e.refuels.entered[0]
	for _, tt := range []struct {
		name, method, url, body string
		entered                 []EnteredRefuelCost
	}{
		{"entered", http.MethodPut, lunch, refuelBody, nil},
		{"replaced", http.MethodPut, lunch, `{"amount_minor":1,"litres":null,"note":null}`, []EnteredRefuelCost{entered}},
		{"deleted", http.MethodDelete, lunch, "", []EnteredRefuelCost{entered}},
		{"an orphan attached", http.MethodPut, base + "/refuel-costs/orphans/" + costID(9) + "/refuel", attach, []EnteredRefuelCost{orphan}},
		{
			"an orphan attached to one with a cost", http.MethodPut, base + "/refuel-costs/orphans/" + costID(9) + "/refuel", attach,
			[]EnteredRefuelCost{entered, orphan},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e.refuels.entered = slices.Clone(tt.entered)
			typ := ""
			if tt.body != "" {
				typ = jsonType
			}
			resp, body := do(t, noFollow(), tt.method, tt.url, typ, tt.body, c)
			if resp.status != http.StatusNotFound {
				t.Errorf("status %d %s", resp.status, body)
			}
			wantError(t, body, codeNotFound)
			if !slices.Equal(e.refuels.entered, tt.entered) {
				t.Errorf("costs %+v, want %+v", e.refuels.entered, tt.entered)
			}
		})
	}
	e.server.Limits = &historyLimit{account: account, from: h(12, 15)} // dated at the limit: shown
	if resp, body := do(t, noFollow(), http.MethodPut, lunch, jsonType, refuelBody, c); resp.status != http.StatusOK {
		t.Errorf("put on a refuel at the limit: %d %s", resp.status, body)
	}
}

func TestRefuelErrors(t *testing.T) {
	e, c := refuelEnv(t)
	logs := logged(e)
	e.refuels.err = errors.New("boom")
	e.clk.Advance(18 * time.Hour)
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, "/vehicles/" + car + "/refuels", ""},
		{http.MethodGet, "/vehicles/" + car + "/refuels/" + eveningRefuel, ""},
		{http.MethodGet, "/vehicles/" + car + "/stats", ""},
		{http.MethodPut, "/vehicles/" + car + "/refuels/" + eveningRefuel + "/cost", refuelBody},
		{http.MethodDelete, "/vehicles/" + car + "/refuels/" + eveningRefuel + "/cost", ""},
		{http.MethodGet, "/refuel-costs/orphans", ""},
		{http.MethodPut, "/refuel-costs/orphans/" + costID(9) + "/refuel", `{"vehicle":"` + car + `","refuel":"` + eveningRefuel + `"}`},
		{http.MethodDelete, "/refuel-costs/orphans/" + costID(9), ""},
	} {
		typ := ""
		if tt.body != "" {
			typ = jsonType
		}
		resp, body := do(t, noFollow(), tt.method, e.api.URL+"/api/v1"+tt.path, typ, tt.body, c)
		if resp.status != http.StatusInternalServerError || strings.Contains(body, "boom") {
			t.Errorf("%s %s: %d %s", tt.method, tt.path, resp.status, body)
		}
	}
	if !strings.Contains(logs.String(), "boom") {
		t.Error("the error is not logged")
	}
}

// The statistics count the refuels apart from the charges, their costs in the account's
// currency only.
func TestStatsRefuels(t *testing.T) {
	e, c := refuelEnv(t)
	e.clk.Advance(18 * time.Hour)
	u := e.api.URL + "/api/v1/vehicles/" + car
	if resp, body := do(t, noFollow(), http.MethodPut, u+"/refuels/"+eveningRefuel+"/cost", jsonType, refuelBody, c); resp.status != http.StatusOK {
		t.Fatalf("put: %d %s", resp.status, body)
	}
	e.refuels.entered = append(e.refuels.entered, EnteredRefuelCost{ID: costID(3), VehicleID: car, RefuelCost: core.RefuelCost{
		RefuelDetectedAt: h(23, 0), WindowAfter: h(22, 0), WindowBefore: h(23, 0), AmountMinor: 77,
	}})
	_, body := get(t, noFollow(), u+"/stats?from=2026-09-28T00:00:00Z&bucket=day", c)
	golden(t, "stats-refuels.json", body)

	refuels := func() refuelStatsJSON {
		t.Helper()
		var s struct {
			Totals struct {
				Refuels refuelStatsJSON `json:"refuels"`
			} `json:"totals"`
		}
		_, body := get(t, noFollow(), u+"/stats", c)
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatal(err)
		}
		return s.Totals.Refuels
	}
	want := refuelStatsJSON{
		Count: 2, Litres: 12.5 + 56.12, Cost: costSumJSON{98750, 98750}, CostUnknown: 1, OrphanedCosts: orphanedCostsJSON{1, 77},
	}
	if got := refuels(); got != want {
		t.Errorf("refuels %+v, want %+v", got, want)
	}
	// The litres of the receipt stay: they have their unit.
	want.Cost, want.CostUnknown, want.OrphanedCosts, want.Litres = costSumJSON{}, 2, orphanedCostsJSON{}, 12.5+56.75
	delete(e.settings.currency, account)
	if got := refuels(); got != want {
		t.Errorf("without a currency %+v, want %+v", got, want)
	}
	e.settings.currency[account] = eur
	e.server.Limits = &historyLimit{account: account, noCosts: true}
	if got := refuels(); got != want {
		t.Errorf("without the costs %+v, want %+v", got, want)
	}
	// A refuel before every trip and charge starts the period.
	e.server.Limits = nil
	early := e.refuels.refuels[car][0]
	early.DetectedAt, early.Filled = h(-20, 0), core.Bounds{After: h(-22, 0), Before: h(-21, 0)}
	e.refuels.refuels[car] = slices.Insert(e.refuels.refuels[car], 0, early)
	if got := refuels(); got.Count != 3 {
		t.Errorf("a refuel before the first trip: %+v", got)
	}
}

// A plug-in hybrid's trips tell their fuel, and its statistics what they burned, by day
// too; another vehicle's have none, whatever is stored.
func TestTripFuelJSON(t *testing.T) {
	e, c := readerEnv(t)
	e.clk.Advance(18 * time.Hour)
	base := e.api.URL + "/api/v1/vehicles/" + car
	e.reader.trips[car] = slices.Clone(e.reader.trips[car])
	e.reader.trips[car][0].Fuel = some(core.Fuel{Litres: 0.04, ErrorL: 0.02})
	stats := func() string {
		t.Helper()
		resp, body := get(t, noFollow(), base+"/stats?from=2026-09-28T00:00:00Z&bucket=day", c)
		if resp.status != http.StatusOK {
			t.Fatalf("stats: %d %s", resp.status, body)
		}
		return body
	}
	if body := stats(); strings.Count(body, `"fuel":null`) != 2 {
		t.Errorf("an electric car's: %s", body)
	}
	e.reader.current[car] = append(slices.Clone(e.reader.current[car]), core.Record{
		FetchedAt: h(7, 40), CheckedAt: h(7, 40), Snapshot: details("V60", 2027, 18.819, false),
	})
	golden(t, "stats-fuel.json", stats())
	_, body := get(t, noFollow(), base+"/trips/"+e.reader.trips[car][0].DetectedAt.Format(time.RFC3339), c)
	golden(t, "trip-fuel.json", body)

	// Nothing in the period yet: a plug-in hybrid's all the same, not an electric car's.
	e.reader.trips[car], e.reader.charges[car] = nil, nil
	if _, body := get(t, noFollow(), base+"/stats", c); !strings.Contains(body, `"fuel":{"litres":0,"unknown":0,`) {
		t.Errorf("without a trip: %s", body)
	}
}

// The state tells the tank of a plug-in hybrid, and never an electric car's.
func TestStateFuel(t *testing.T) {
	e, c := readerEnv(t)
	at := h(7, 40)
	tank := core.Record{FetchedAt: at, CheckedAt: at.Add(5 * time.Minute), Snapshot: core.Snapshot{Covers: core.FieldFuel, FuelL: core.Some(41.5, at)}}
	use := core.Record{FetchedAt: at, CheckedAt: at, Snapshot: core.Snapshot{Covers: core.FieldFuelUse, FuelRangeKm: core.Some(520.0, at)}}
	model := func(p core.Powertrain) core.Record {
		return core.Record{FetchedAt: at, CheckedAt: at, Snapshot: core.Snapshot{Covers: core.FieldModel, Powertrain: some(p)}}
	}
	records := e.reader.current[car]
	e.reader.current[car] = append(slices.Clone(records), tank, use, model(core.PlugInHybrid))
	_, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/state", c)
	golden(t, "state-fuel.json", body)

	e.reader.current[car] = append(slices.Clone(records), tank, use, model(core.Electric))
	_, body = get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/state", c)
	if !strings.Contains(body, `"fuel_l":null,"fuel_range_km":null`) {
		t.Errorf("an electric car's: %s", body)
	}
}
