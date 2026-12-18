package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"runsten/internal/core"
)

// A charge's place set by hand wins over its position, outside every place included;
// its cost, the filter by place and the statistics follow it; removed, the position
// decides again.
func TestChargePlace(t *testing.T) {
	e, c := readerEnv(t)
	base := e.api.URL + "/api/v1/vehicles/" + car
	home := homePlace(t).ID
	const evening = "2026-09-28T18:30:00.000000Z" // at home by its position
	put := func(id, body string) (reply, string) {
		t.Helper()
		return do(t, noFollow(), http.MethodPut, base+"/charges/"+id+"/place", jsonType, body, c)
	}
	del := func(id string) (reply, string) {
		t.Helper()
		return do(t, noFollow(), http.MethodDelete, base+"/charges/"+id+"/place", "", "", c)
	}
	type view struct {
		Place *struct {
			ID string `json:"id"`
		} `json:"place"`
		PlaceOrigin *string `json:"place_origin"`
		Cost        *struct {
			Source string `json:"source"`
		} `json:"cost"`
	}
	read := func(body string) view {
		t.Helper()
		var v view
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	charge := func(id string) view {
		t.Helper()
		_, body := get(t, noFollow(), base+"/charges/"+id, c)
		return read(body)
	}
	at := func(place string) []string {
		t.Helper()
		_, body := get(t, noFollow(), base+"/charges?from=2026-09-27T00:00:00Z&to=2026-09-30T00:00:00Z&place="+url.QueryEscape(place), c)
		var p struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		if err := json.Unmarshal([]byte(body), &p); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, i := range p.Items {
			ids = append(ids, i.ID)
		}
		return ids
	}
	origin := func(v view) string {
		if v.PlaceOrigin == nil {
			return "null"
		}
		return *v.PlaceOrigin
	}

	if v := charge(evening); v.Place == nil || v.Place.ID != home || origin(v) != "position" || v.Cost == nil {
		t.Fatalf("before: %+v", v)
	}
	if v := charge(night); v.Place != nil || origin(v) != "null" {
		t.Fatalf("night before: %+v", v)
	}

	// Outside every place: no tariff, so no cost; listed outside.
	resp, body := put(evening, `{"place":null}`)
	if resp.status != http.StatusOK {
		t.Fatalf("put outside: %d %s", resp.status, body)
	}
	if v := read(body); v.Place != nil || origin(v) != "hand" || v.Cost != nil {
		t.Errorf("set outside: %s", body)
	}
	if ids := at("outside"); !slices.Equal(ids, []string{evening}) {
		t.Errorf("outside lists %v", ids)
	}
	if ids := at(home); len(ids) != 0 {
		t.Errorf("home lists %v", ids)
	}

	// The charge without a position, set at home: home's tariff.
	resp, body = put(night, `{"place":"`+home+`"}`)
	if resp.status != http.StatusOK {
		t.Fatalf("put home: %d %s", resp.status, body)
	}
	if v := read(body); v.Place == nil || v.Place.ID != home || origin(v) != "hand" {
		t.Errorf("set at home: %s", body)
	}
	if ids := at(home); !slices.Equal(ids, []string{night}) {
		t.Errorf("home lists %v", ids)
	}
	if ids := at("no_position"); len(ids) != 0 {
		t.Errorf("no_position lists %v", ids)
	}

	for _, tt := range []struct{ id, body string }{
		{evening, `{"place":"00000000-0000-4000-8000-000000000000"}`}, // a place the account lacks
		{evening, `{"place":"home"}`},
		{"2026-01-01T00:00:00.000000Z", `{"place":null}`},
	} {
		resp, body := put(tt.id, tt.body)
		if resp.status != http.StatusNotFound {
			t.Errorf("put %s %s: %d %s", tt.id, tt.body, resp.status, body)
		}
		wantError(t, body, "not_found")
	}
	if resp, body := put(evening, `{"place":3}`); resp.status != http.StatusBadRequest {
		t.Errorf("put of a number: %d %s", resp.status, body)
	}
	resp, body = do(t, noFollow(), http.MethodPut, base+"/charges/"+evening+"/place", "text/plain", `{"place":null}`, c)
	if resp.status != http.StatusUnsupportedMediaType {
		t.Errorf("put as text: %d %s", resp.status, body)
	}
	if v := charge(evening); v.Place != nil || origin(v) != "hand" {
		t.Errorf("a refused write changed the charge: %+v", v)
	}

	// Removed: the position decides again, and removing nothing is no error.
	for range 2 {
		if resp, body := del(evening); resp.status != http.StatusNoContent {
			t.Fatalf("delete: %d %s", resp.status, body)
		}
	}
	if v := charge(evening); v.Place == nil || v.Place.ID != home || origin(v) != "position" || v.Cost == nil {
		t.Errorf("after delete: %+v", v)
	}
	if resp, body := del("2026-01-01T00:00:00.000000Z"); resp.status != http.StatusNotFound {
		t.Errorf("delete of no charge: %d %s", resp.status, body)
	}
}

// A token sets a charge's place and removes it when given the scope charges:place, never
// without it.
func TestChargePlaceToken(t *testing.T) {
	e, c := readerEnv(t)
	u := e.api.URL + "/api/v1/vehicles/" + car + "/charges/" + night + "/place"
	home := homePlace(t).ID

	t.Run("a token without the scope", func(t *testing.T) {
		bearer := tokenWith(t, e, c, "trips:mark", "notifications")
		for _, m := range []string{http.MethodPut, http.MethodDelete} {
			resp, body := withBearer(t, m, u, bearer, jsonType, `{"place":"`+home+`"}`)
			if resp.status != http.StatusForbidden || resp.header.Get("WWW-Authenticate") != `Bearer error="insufficient_scope", scope="charges:place"` {
				t.Errorf("%s: %d %v", m, resp.status, resp.header)
			}
			wantError(t, body, "insufficient_scope")
		}
	})

	t.Run("a token with it", func(t *testing.T) {
		bearer := tokenWith(t, e, c, "charges:place")
		resp, body := withBearer(t, http.MethodPut, u, bearer, jsonType, `{"place":"`+home+`"}`)
		if resp.status != http.StatusOK || !strings.Contains(body, `"place_origin":"hand"`) {
			t.Fatalf("put: %d %s", resp.status, body)
		}
		// Not a write that scope allows.
		if resp, _ := withBearer(t, http.MethodPost, e.api.URL+"/api/v1/places", bearer, jsonType, workBody); resp.status != http.StatusForbidden {
			t.Errorf("another write: %d", resp.status)
		}
		if resp, body := withBearer(t, http.MethodDelete, u, bearer, "", ""); resp.status != http.StatusNoContent {
			t.Fatalf("delete: %d %s", resp.status, body)
		}
		if _, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/charges/"+night, c); strings.Contains(body, `"place_origin":"hand"`) {
			t.Errorf("after delete: %s", body)
		}
	})
}

// A charge set at a place by hand has no address, though its position lies outside
// every place; set outside, it keeps its own.
func TestChargeAddressByHand(t *testing.T) {
	places := []core.Place{{ID: "p1", Name: "Home", Position: home, RadiusM: 100}}
	book := addressBook{core.CellOf(work): villeurbanne}
	c := core.Charge{Position: core.Some(work, h(4, 0))}
	if got := chargeOf(c, places, core.Value[core.Cost]{}, book, core.DefaultCostParams()).Address; got == nil || *got != "Avenue Roger Salengro, Villeurbanne" {
		t.Errorf("outside every place: %v", got)
	}
	c.PlaceMark = core.Value[core.PlaceMark]{V: core.PlaceMark{PlaceID: core.Value[string]{V: "p1", OK: true}}, OK: true}
	if got := chargeOf(c, places, core.Value[core.Cost]{}, book, core.DefaultCostParams()); got.Address != nil || got.AddressSource.ok {
		t.Errorf("set at home by hand: %v, %+v", got.Address, got.AddressSource)
	}
}
