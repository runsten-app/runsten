package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"runsten/internal/core"
)

// SetVehicleModel writes the choice like the store, without checking it.
func (m *memReader) SetVehicleModel(_ context.Context, acc, vehicle, variantID string, acMaxKW core.Value[float64]) error {
	m.writes++
	if m.modelErr != nil {
		return m.modelErr
	}
	for i, v := range m.vehicles[acc] {
		if v.ID == vehicle {
			m.vehicles[acc][i].VariantID, m.vehicles[acc][i].ACMaxKW = variantID, acMaxKW
			return nil
		}
	}
	return ErrNotFound
}

func TestEffectiveModel(t *testing.T) {
	cat := mustCatalog(t)
	const (
		single = "YV12ZEL9XRS000001" // motor code EL: an EX30 Single Motor
		other  = "YV1SMLT0000DT0001" // a code no EX30 lists: Single and Twin Motor alike
	)
	ex30 := details("EX30", 2024, 69.0, true)
	xc40 := details("XC40", 2021, 78.012, true)
	// The consent of the Pleos Vehicle Data API: the maker's sellname as the family,
	// the capacity of batteryCapacity, the year of the VIN. kiaConsent is the
	// simulator's EV6 of demonstration; ioniqEV and sorento are the doc's examples
	// (the latter a combustion car, offered by the catalog to nothing).
	kiaVIN := "KNAPC81ABPP000001"
	kiaConsent := details("EV6", 2023, 77.4, true)
	kiaMisspelt := core.Snapshot{
		Covers: kiaConsent.Covers, CapacityKWh: kiaConsent.CapacityKWh,
		Family: some("EV-6"), ModelYear: kiaConsent.ModelYear, Powertrain: kiaConsent.Powertrain,
	}
	ioniqEV := core.Snapshot{Covers: core.FieldModel, Family: some("IONIQ"), Powertrain: some(core.Electric)}
	// The garage of FordConnect Query: the make, the model's name and its year, no
	// capacity. fordRenamed is a name the catalog does not know, as Ford may write it.
	fordVIN := "WF0TESTPUMA000001"
	ford := func(family string, year int) core.Snapshot {
		return core.Snapshot{
			Covers: core.FieldModel, Brand: some("ford"), Family: some(family), ModelYear: some(year), Powertrain: some(core.Electric),
		}
	}
	fordRenamed := ford("Explorer EV", 2026)
	sorento := core.Snapshot{Covers: core.FieldModel, Family: some("Sorento"), Powertrain: some(core.OtherPowertrain)}
	tests := []struct {
		name        string
		details     core.Snapshot
		vin, chosen string
		stated      core.Value[float64]
		// The vehicle's provider: a car of the Pleos Vehicle Data API keeps the brand
		// its provider names.
		provider string
		// The variant in effect, its source, the charger stated and the one in effect.
		variant  string
		source   variantSourceJSON
		statedKW core.Value[float64]
		chargerK core.Value[float64]
	}{
		{"recognized, the option not stated: 22", ex30, single, "", core.Value[float64]{}, "", "ex30-er-2024", variantDetected, core.Value[float64]{}, some(22.0)},
		{"recognized, 11 stated", ex30, single, "", some(11.0), "", "ex30-er-2024", variantDetected, some(11.0), some(11.0)},
		{"recognized, 22 stated", ex30, single, "", some(22.0), "", "ex30-er-2024", variantDetected, some(22.0), some(22.0)},
		{"a charger of no variant: ignored", ex30, single, "", some(7.4), "", "ex30-er-2024", variantDetected, core.Value[float64]{}, some(22.0)},
		{"no option: the standard charger", xc40, other, "", core.Value[float64]{}, "", "xc40-twin-2021", variantDetected, core.Value[float64]{}, some(11.0)},
		{"the option of another variant: ignored", xc40, other, "", some(22.0), "", "xc40-twin-2021", variantDetected, core.Value[float64]{}, some(11.0)},
		{"chosen among the candidates", ex30, other, "ex30-twin-2024", some(11.0), "", "ex30-twin-2024", variantChosen, some(11.0), some(11.0)},
		{"chosen over the recognized", ex30, single, "ex30-lfp-2024", core.Value[float64]{}, "", "ex30-lfp-2024", variantChosen, core.Value[float64]{}, some(11.0)},
		{"chosen, the charger of the recognized no longer", ex30, single, "ex30-lfp-2024", some(22.0), "", "ex30-lfp-2024", variantChosen, core.Value[float64]{}, some(11.0)},
		{"chosen of another model year", ex30, other, "ex30-p8-2027", core.Value[float64]{}, "", "ex30-p8-2027", variantChosen, core.Value[float64]{}, some(22.0)},
		{"chosen, gone from the catalog: recognized", ex30, single, "ex30-gone", core.Value[float64]{}, "", "ex30-er-2024", variantDetected, core.Value[float64]{}, some(22.0)},
		{"chosen, of another family: recognized", xc40, other, "ex30-er-2024", some(22.0), "", "xc40-twin-2021", variantDetected, core.Value[float64]{}, some(11.0)},
		{"chosen, gone, none recognized", ex30, other, "ex30-gone", some(11.0), "", "", "", core.Value[float64]{}, core.Value[float64]{}},
		{"none chosen, none recognized", ex30, other, "", some(11.0), "", "", "", core.Value[float64]{}, core.Value[float64]{}},
		{"a hybrid at an electric's capacity: neither", details("EX30", 2024, 69.0, false), single, "ex30-er-2024", some(11.0), "", "", "", core.Value[float64]{}, core.Value[float64]{}},
		// No option: the one charger bounds the costs.
		{"a hybrid recognized", details("V60", 2027, 18.819, false), other, "", core.Value[float64]{}, "", "v60-phev-2022", variantDetected, core.Value[float64]{}, some(6.4)},
		{"a hybrid, an electric chosen: recognized", details("XC40", 2021, 10.7, false), other, "xc40-twin-2021", core.Value[float64]{}, "", "xc40-phev-2020", variantDetected, core.Value[float64]{}, some(3.7)},
		{"a hybrid chosen", details("V60", 2022, 0, false), other, "v60-phev-2020", some(3.7), "", "v60-phev-2020", variantChosen, some(3.7), some(3.7)},
		{"details never read", core.Snapshot{}, single, "ex30-er-2024", some(11.0), "", "", "", core.Value[float64]{}, core.Value[float64]{}},
		{"unknown family", details("EX-SIM", 2026, 80, true), single, "ex30-er-2024", core.Value[float64]{}, "", "", "", core.Value[float64]{}, core.Value[float64]{}},
		// A car of the Pleos Vehicle Data API: its provider names the brand, the consent
		// the family, and the maker may spell it otherwise than the catalog does.
		{"a Pleos Kia: the consent's EV6 recognized", kiaConsent, kiaVIN, "", core.Value[float64]{}, "pleos_kia", "ev6-long-2021", variantDetected, core.Value[float64]{}, some(11.0)},
		{"a family spelled otherwise: the brand's variant chosen", kiaMisspelt, kiaVIN, "ev6-long-2021", core.Value[float64]{}, "pleos_kia", "ev6-long-2021", variantChosen, core.Value[float64]{}, some(11.0)},
		// The first European Ioniq 5 Long Range, of 72.6 kWh, apart from the 77.4 kWh one.
		{"a 2021 Ioniq 5 of 72.6 kWh", details("IONIQ 5", 2021, 72.6, true), "KMHKN81ABMU000001", "", core.Value[float64]{}, "pleos_hyundai", "ioniq5-long-72-2021", variantDetected, core.Value[float64]{}, some(11.0)},
		{"a 2022 Ioniq 5 of 77.4 kWh", details("IONIQ 5", 2022, 77.4, true), "KMHKN81ABNU000001", "", core.Value[float64]{}, "pleos_hyundai", "ioniq5-long-2021", variantDetected, core.Value[float64]{}, some(11.0)},
		{"the doc's Ioniq Electric: no year, no capacity", ioniqEV, "TMAPJ81ABPP000001", "", core.Value[float64]{}, "pleos_hyundai", "ioniq-electric-2016", variantDetected, core.Value[float64]{}, some(6.6)},
		{"the doc's Sorento: a combustion car, told by nothing", sorento, "TEST111111111TEST", "", core.Value[float64]{}, "pleos_kia", "", "", core.Value[float64]{}, core.Value[float64]{}},
		// A Ford: recognized when one variant alone is of its model and year, its
		// capacity not being read.
		{"a Ford alone of its year", ford("Puma Gen-E", 2025), fordVIN, "", core.Value[float64]{}, "ford", "puma-gen-e-2025", variantDetected, core.Value[float64]{}, some(11.0)},
		{"a Ford, several of its year: none", ford("Explorer", 2026), fordVIN, "", core.Value[float64]{}, "ford", "", "", core.Value[float64]{}, core.Value[float64]{}},
		{"a Ford, one of them chosen", ford("Explorer", 2026), fordVIN, "explorer-er-awd-2026", core.Value[float64]{}, "ford", "explorer-er-awd-2026", variantChosen, core.Value[float64]{}, some(11.0)},
		{"a Ford named otherwise: the brand's variant chosen", fordRenamed, fordVIN, "explorer-sr-lfp-2026", core.Value[float64]{}, "ford", "explorer-sr-lfp-2026", variantChosen, core.Value[float64]{}, some(11.0)},
		{"a Ford named otherwise, nothing chosen: none", fordRenamed, fordVIN, "", core.Value[float64]{}, "ford", "", "", core.Value[float64]{}, core.Value[float64]{}},
		{"a name the catalog does not know, of another provider: none", fordRenamed, fordVIN, "explorer-sr-lfp-2026", core.Value[float64]{}, "volvo", "", "", core.Value[float64]{}, core.Value[float64]{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := effectiveModel(cat, tt.details, Vehicle{VIN: tt.vin, VariantID: tt.chosen, ACMaxKW: tt.stated, Provider: tt.provider})
			if m.Variant.OK != (tt.variant != "") || m.Variant.V.ID != tt.variant || m.Source != tt.source {
				t.Errorf("variant %+v (%v), source %q; want %q, %q", m.Variant.V.ID, m.Variant.OK, m.Source, tt.variant, tt.source)
			}
			if m.StatedChargerKW != tt.statedKW || m.ChargerKW != tt.chargerK {
				t.Errorf("charger stated %+v, in effect %+v; want %+v, %+v", m.StatedChargerKW, m.ChargerKW, tt.statedKW, tt.chargerK)
			}
			if m.Family != tt.details.Family || m.ModelYear != tt.details.ModelYear {
				t.Errorf("family %+v, year %+v", m.Family, m.ModelYear)
			}
		})
	}
}

// TestEffectiveModelByBrand: a Polestar of the Data Portal tells its brand and model
// year, not its family. A variant of the brand chosen holds and sets the family; one of
// another brand does not.
func TestEffectiveModelByBrand(t *testing.T) {
	cat := mustCatalog(t)
	for _, tt := range []struct {
		name, chosen, variant, family string
	}{
		{"chosen", "ps2-lr-dual-2021", "ps2-lr-dual-2021", "Polestar 2"},
		{"chosen, of another year", "ps3-dual-2026", "ps3-dual-2026", "Polestar 3"},
		{"chosen, of another brand: none", "ex30-er-2024", "", ""},
		{"none chosen, several fit: none", "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := effectiveModel(cat, polestarDetails(2024), Vehicle{VIN: polestarVIN, VariantID: tt.chosen})
			if m.Variant.V.ID != tt.variant || m.Family.V != tt.family || m.Family.OK != (tt.family != "") {
				t.Errorf("variant %q, family %+v; want %q, %q", m.Variant.V.ID, m.Family, tt.variant, tt.family)
			}
			if !m.ModelYear.OK || m.ModelYear.V != 2024 || len(m.Match.Candidates) == 0 {
				t.Errorf("year %+v, candidates %v", m.ModelYear, m.Match.Candidates)
			}
		})
	}
}

func TestVariantsJSON(t *testing.T) {
	e, c := readerEnv(t)
	resp, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+chosen+"/variants", c)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "variants.json", body)

	ids := func(body string) string {
		t.Helper()
		var l struct {
			Items []struct {
				ID        string `json:"id"`
				Candidate bool   `json:"candidate"`
			} `json:"items"`
		}
		if err := json.Unmarshal([]byte(body), &l); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range l.Items {
			id := v.ID
			if v.Candidate {
				id += "*"
			}
			out = append(out, id)
		}
		return strings.Join(out, " ")
	}
	for _, tt := range []struct {
		name    string
		vin     string
		details core.Snapshot
		want    string
	}{
		{
			"recognized: the only candidate", "YV1SMLT0000DT0001", details("XC40", 2021, 78.012, true),
			"xc40-twin-2021* xc40-single-2022 xc40-single-2024 xc40-er-2024 xc40-twin-2024",
		},
		{
			"nothing fits: no candidate", "YV1SMLT0000DT0001", details("XC40", 2021, 50, true),
			"xc40-twin-2021 xc40-single-2022 xc40-single-2024 xc40-er-2024 xc40-twin-2024",
		},
		{
			"every one fits: no candidate", "",
			core.Snapshot{Covers: core.FieldModel, Family: some("Polestar 3"), Powertrain: some(core.Electric)},
			"ps3-2024 ps3-rear-2026 ps3-dual-2026",
		},
		{
			"a Polestar of the Data Portal: the brand's, those of its year first", polestarVIN, polestarDetails(2024),
			"ps2-sr-2024* ps2-lr-single-2024* ps2-lr-dual-2021* ps2-lr-dual-2025* ps3-2024* ps4-2024* " +
				"ps2-sr-2021 ps2-sr-2022 ps2-sr-2025 ps2-lr-single-2021 ps3-rear-2026 ps3-dual-2026 ps5-2025",
		},
		{"unknown family", "", details("EX-SIM", 2026, 80, true), ""},
		{
			"a plug-in hybrid: the family's plug-in hybrids", "", details("V60", 2021, 11.832, false),
			"v60-phev-2020* v60-t8-2019 v60-phev-2022",
		},
		{"a plug-in hybrid at an electric's capacity", "", details("XC40", 2021, 78.012, false), "xc40-phev-2020"},
		{
			"a combustion car", "",
			core.Snapshot{Covers: core.FieldModel, Family: some("XC40"), Powertrain: some(core.OtherPowertrain)},
			"",
		},
		{"details never read", "", core.Snapshot{}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e.reader.vehicles[account][0].VIN = tt.vin
			e.reader.current[car] = []core.Record{{FetchedAt: h(5, 0), CheckedAt: h(5, 0), Snapshot: tt.details}}
			resp, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/variants", c)
			if resp.status != http.StatusOK {
				t.Fatalf("status %d: %s", resp.status, body)
			}
			if got := ids(body); got != tt.want {
				t.Errorf("variants %q\nwant     %q", got, tt.want)
			}
		})
	}
}

func TestPutVehicleModel(t *testing.T) {
	e, c := readerEnv(t)
	u := e.api.URL + "/api/v1/vehicles/"
	put := func(vehicle, body string) (reply, string) {
		t.Helper()
		return do(t, noFollow(), http.MethodPut, u+vehicle+"/model", jsonType, body, c)
	}
	model := func(body string) string {
		t.Helper()
		var v struct {
			Model json.RawMessage `json:"model"`
		}
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		return string(v.Model)
	}

	// The choice of the fixtures, written again: the golden response.
	resp, body := put(chosen, `{"variant_id":"ex30-er-2024","ac_max_kw":11}`)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "vehicle-model.json", body)

	for _, tt := range []struct{ name, body, want string }{
		{
			"the Twin Motor, charger not stated", `{"variant_id":"ex30-twin-2024","ac_max_kw":null}`,
			`{"family":"EX30","model_year":2024,"variant":{"id":"ex30-twin-2024","name":"EX30 Twin Motor Performance / Cross Country",` +
				`"gross_kwh":69,"net_kwh":64,"ac_max_kw":11,"ac_option_kw":22,"dc_max_kw":153},"variant_source":"chosen","ac_max_kw":null,"powertrain":"electric"}`,
		},
		{
			"back to the recognition: none", `{"variant_id":null,"ac_max_kw":null}`,
			`{"family":"EX30","model_year":2024,"variant":null,"variant_source":null,"ac_max_kw":null,"powertrain":"electric"}`,
		},
	} {
		resp, body := put(chosen, tt.body)
		if resp.status != http.StatusOK || model(body) != tt.want {
			t.Errorf("%s: %d\n%s\nwant %s", tt.name, resp.status, model(body), tt.want)
		}
		// What was written shows on every read.
		if _, read := get(t, noFollow(), u+chosen, c); model(read) != tt.want {
			t.Errorf("%s, read again: %s", tt.name, model(read))
		}
	}

	// The recognized XC40: its charger can be stated without choosing the variant.
	resp, body = put(car, `{"variant_id":null,"ac_max_kw":11}`)
	if resp.status != http.StatusOK || !strings.Contains(body, `"variant_source":"detected","ac_max_kw":11,"powertrain":"electric"}`) {
		t.Errorf("charger of the recognized variant: %d %s", resp.status, body)
	}

	// A Polestar without a family: a variant of its brand, which sets the family.
	resp, body = put(shared, `{"variant_id":"ps2-lr-single-2024","ac_max_kw":null}`)
	if resp.status != http.StatusOK || !strings.HasPrefix(model(body), `{"family":"Polestar 2","model_year":2024,"variant":{"id":"ps2-lr-single-2024"`) {
		t.Errorf("a variant of the brand: %d %s", resp.status, model(body))
	}

	writes := e.reader.writes
	for _, tt := range []struct{ name, vehicle, body, field string }{
		{"another brand", shared, `{"variant_id":"ex30-er-2024","ac_max_kw":null}`, "variant_id"},
		{"unknown variant", chosen, `{"variant_id":"ex30-gone","ac_max_kw":null}`, "variant_id"},
		{"another family", chosen, `{"variant_id":"xc40-twin-2021","ac_max_kw":null}`, "variant_id"},
		{"no family read", parked, `{"variant_id":"ex30-er-2024","ac_max_kw":null}`, "variant_id"},
		{"a charger of no variant", chosen, `{"variant_id":"ex30-er-2024","ac_max_kw":7.4}`, "ac_max_kw"},
		{"the option the variant lacks", chosen, `{"variant_id":"ex30-lfp-2024","ac_max_kw":22}`, "ac_max_kw"},
		{"the option the recognized lacks", car, `{"variant_id":null,"ac_max_kw":22}`, "ac_max_kw"},
		{"a charger without a variant", chosen, `{"variant_id":null,"ac_max_kw":11}`, "ac_max_kw"},
		{"a charger of zero", chosen, `{"variant_id":"ex30-er-2024","ac_max_kw":0}`, "ac_max_kw"},
		{"an empty ID", chosen, `{"variant_id":"","ac_max_kw":null}`, "variant_id"},
		{"a key missing", chosen, `{"variant_id":"ex30-er-2024"}`, "ac_max_kw"},
		{"an unknown key", chosen, `{"variant_id":null,"ac_max_kw":null,"id":"x"}`, "id"},
		{"not JSON", chosen, `{`, ""},
	} {
		resp, body := put(tt.vehicle, tt.body)
		if resp.status != http.StatusBadRequest || !strings.Contains(body, tt.field) {
			t.Errorf("%s: %d %s", tt.name, resp.status, body)
		}
		wantError(t, body, codeInvalidBody)
	}
	for _, contentType := range []string{"", "text/plain"} {
		resp, body := do(t, noFollow(), http.MethodPut, u+chosen+"/model", contentType, `{"variant_id":null,"ac_max_kw":null}`, c)
		if resp.status != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: %d", contentType, resp.status)
		}
		wantError(t, body, codeUnsupportedMediaType)
	}
	for _, id := range []string{foreign, "0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a09", "not-a-uuid"} {
		for _, req := range []struct{ method, suffix, body string }{
			{http.MethodPut, "/model", `{"variant_id":null,"ac_max_kw":null}`},
			{http.MethodGet, "/variants", ""},
		} {
			resp, body := do(t, noFollow(), req.method, u+id+req.suffix, jsonType, req.body, c)
			if resp.status != http.StatusNotFound {
				t.Errorf("%s %s%s: %d", req.method, id, req.suffix, resp.status)
			}
			wantError(t, body, codeNotFound)
		}
	}
	if e.reader.writes != writes {
		t.Errorf("%d refused writes reached the store", e.reader.writes-writes)
	}
	if v := e.reader.vehicles["other"][0]; v.VariantID != "" || v.ACMaxKW.OK {
		t.Errorf("another account's vehicle written: %+v", v)
	}

	// The vehicle gone between the read and the write.
	e.reader.modelErr = ErrNotFound
	if resp, body := put(chosen, `{"variant_id":null,"ac_max_kw":null}`); resp.status != http.StatusNotFound {
		t.Errorf("gone: %d %s", resp.status, body)
	}
}

func TestVehicleModelErrors(t *testing.T) {
	e, c := readerEnv(t)
	logs := logged(e)
	u := e.api.URL + "/api/v1/vehicles/" + chosen
	e.reader.modelErr = errors.New("boom")
	resp, body := do(t, noFollow(), http.MethodPut, u+"/model", jsonType, `{"variant_id":null,"ac_max_kw":null}`, c)
	if resp.status != http.StatusInternalServerError || strings.Contains(body, "boom") {
		t.Errorf("write failed: %d %s", resp.status, body)
	}
	wantError(t, body, codeInternal)

	// The details not read: the reader fails once the vehicle is found.
	e.reader.modelErr = nil
	e.server.States = failingStates{}
	for _, req := range []struct{ method, path, body string }{
		{http.MethodGet, "/variants", ""},
		{http.MethodPut, "/model", `{"variant_id":null,"ac_max_kw":null}`},
	} {
		resp, body := do(t, noFollow(), req.method, u+req.path, jsonType, req.body, c)
		if resp.status != http.StatusInternalServerError {
			t.Errorf("%s %s: %d %s", req.method, req.path, resp.status, body)
		}
		wantError(t, body, codeInternal)
	}
	if !strings.Contains(logs.String(), "boom") || !strings.Contains(logs.String(), errEvents.Error()) {
		t.Errorf("the cause is not logged:\n%s", logs)
	}
}
