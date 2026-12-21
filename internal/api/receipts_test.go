package api

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"runsten/internal/core"
)

func postMultipart(t *testing.T, url string, field string, files map[string]string, extra map[string]string, cookies ...*http.Cookie) (reply, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, content := range files {
		fw, err := mw.CreateFormFile(field, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range extra {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return do(t, noFollow(), http.MethodPost, url, mw.FormDataContentType(), buf.String(), cookies...)
}

func TestReceiptPreviewAndApply(t *testing.T) {
	e, c := readerEnv(t)
	previewURL := e.api.URL + "/api/v1" + receiptPreviewPath
	applyURL := e.api.URL + "/api/v1" + receiptApplyPath

	// Add a second vehicle to the same account to verify account-wide matching.
	car2 := "00000000-0000-0000-0000-000000000002"
	e.reader.vehicles[account] = append(e.reader.vehicles[account], Vehicle{ID: car2, VIN: "YV1SECOND00000002"})
	dcAt := h(12, 5)
	e.reader.charges[car2] = []core.Charge{{
		DetectedAt:   dcAt,
		Start:        core.Bounds{After: h(12, 0), Before: h(12, 5)},
		End:          core.Bounds{After: h(12, 40), Before: h(12, 45)},
		Sources:      []string{"volvo"},
		Type:         some(core.DC),
		EnergySoCKWh: some(30.0), // expected grid = 30 / 0.95 = 31.58 kWh
		Position:     some(core.Position{Lat: 49.124, Lon: 8.598}),
	}}

	// Build a statement covering:
	// - row 2: matches car2's DC charge (matched)
	// - row 3: matches car1's evening charge (matched, at home place)
	// - row 4: no matching charge (unmatched)
	// - row 5: wrong currency (currency_mismatch)
	// - row 6: invalid row (malformed amount)
	csvBody := strings.Join([]string{
		"billing_period_start,billing_period_end,gross_amount,currency_code,billed_quantity_kwh,seller_name,delivery_location,line_note",
		"2026-09-28T12:02:00Z,2026-09-28T12:42:00Z,18.42,EUR,32.1,EnBW mobility+,Bruchsal,DC fast charge",
		"2026-09-28T18:30:00Z,2026-09-28T22:00:00Z,6.50,EUR,30.0,Home tariff,,Evening top-up",
		"2026-09-20T10:00:00Z,,12.00,EUR,20.0,IONITY,,Missing session",
		"2026-09-28T12:02:00Z,,15.00,CHF,30.0,SwissCharge,,Abroad",
		"2026-09-28T10:00:00Z,,bad,EUR,10.0,Broken,,Bad amount",
	}, "\n")

	e.reader.charges[car2][0].Measurement.Reason = "unavailable"
	r, partial := postMultipart(t, previewURL+"?tz=Europe/Berlin", "files", map[string]string{"enbw.csv": csvBody}, nil, c)
	var mixed struct {
		Items []struct {
			Status     string
			Candidates []json.RawMessage
		}
	}
	if r.status != 200 || json.Unmarshal([]byte(partial), &mixed) != nil || len(mixed.Items) != 4 || mixed.Items[0].Status != "unavailable" || len(mixed.Items[0].Candidates) != 0 || mixed.Items[1].Status != "matched" || mixed.Items[3].Status != "unavailable" {
		t.Fatal(r.status, partial)
	}
	// The failed lookup sits inside the batch envelope but outside both lines.
	lines := strings.Split(csvBody, "\n")
	gap := strings.Join([]string{lines[0], lines[2], lines[3]}, "\n")
	if r, body := postMultipart(t, previewURL, "files", map[string]string{"gap.csv": gap}, nil, c); r.status != http.StatusOK || !strings.Contains(body, `"status":"matched"`) {
		t.Fatalf("unrelated reading blocked preview: %d %s", r.status, body)
	}
	e.reader.charges[car2][0].Measurement.Reason = ""
	resp, body := postMultipart(t, previewURL+"?tz=Europe/Berlin", "files", map[string]string{"enbw.csv": csvBody}, nil, c)
	if resp.status != http.StatusOK {
		t.Fatalf("preview status = %d: %s", resp.status, body)
	}
	golden(t, "receipt-preview.json", body)

	var preview struct {
		Currency *string `json:"currency"`
		Items    []struct {
			Row         int    `json:"row"`
			Status      string `json:"status"`
			Fingerprint string `json:"fingerprint"`
			Line        struct {
				GrossAmountMinor  int64    `json:"gross_amount_minor"`
				BilledQuantityKWh *float64 `json:"billed_quantity_kwh"`
				Note              *string  `json:"note"`
			} `json:"line"`
			Candidates []struct {
				VehicleID string `json:"vehicle_id"`
				ChargeID  string `json:"charge_id"`
			} `json:"candidates"`
		} `json:"items"`
		InvalidRows []struct {
			Row int `json:"row"`
		} `json:"invalid_rows"`
	}
	if err := json.Unmarshal([]byte(body), &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Items) != 4 || len(preview.InvalidRows) != 1 || preview.InvalidRows[0].Row != 6 {
		t.Fatalf("unexpected preview counts: items=%d invalid=%+v", len(preview.Items), preview.InvalidRows)
	}
	if preview.Items[0].Status != "matched" || preview.Items[0].Candidates[0].VehicleID != car2 {
		t.Errorf("item 0 = %+v, want matched on car2", preview.Items[0])
	}
	if preview.Items[1].Status != "matched" || preview.Items[1].Candidates[0].VehicleID != car {
		t.Errorf("item 1 = %+v, want matched on car1", preview.Items[1])
	}
	if preview.Items[2].Status != "unmatched" || preview.Items[3].Status != "currency_mismatch" {
		t.Errorf("items 2,3 = %s, %s", preview.Items[2].Status, preview.Items[3].Status)
	}

	// Apply the two matched lines atomically.
	applyPayload, err := json.Marshal(map[string]any{
		"items": []map[string]any{
			{
				"vehicle_id":   preview.Items[0].Candidates[0].VehicleID,
				"charge_id":    preview.Items[0].Candidates[0].ChargeID,
				"amount_minor": preview.Items[0].Line.GrossAmountMinor,
				"energy_kwh":   preview.Items[0].Line.BilledQuantityKWh,
				"note":         preview.Items[0].Line.Note,
				"fingerprint":  preview.Items[0].Fingerprint,
				"replace":      false,
			},
			{
				"vehicle_id":   preview.Items[1].Candidates[0].VehicleID,
				"charge_id":    preview.Items[1].Candidates[0].ChargeID,
				"amount_minor": preview.Items[1].Line.GrossAmountMinor,
				"energy_kwh":   preview.Items[1].Line.BilledQuantityKWh,
				"note":         preview.Items[1].Line.Note,
				"fingerprint":  preview.Items[1].Fingerprint,
				"replace":      false,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", string(applyPayload), c)
	if resp.status != http.StatusOK {
		t.Fatalf("apply status = %d: %s", resp.status, body)
	}
	golden(t, "receipt-apply.json", body)

	// A stored fingerprint does not need fresh charger evidence.
	e.reader.charges[car2][0].Measurement.Reason = "unavailable"
	if r, body := postMultipart(t, previewURL, "files", map[string]string{"enbw.csv": strings.Join(lines[:2], "\n")}, nil, c); r.status != http.StatusOK || !strings.Contains(body, `"already_imported"`) {
		t.Fatalf("already imported: %d %s", r.status, body)
	}
	e.reader.charges[car2][0].Measurement.Reason = ""

	// Re-uploading the exact same CSV now flags both applied lines as already_imported.
	resp, body = postMultipart(t, previewURL, "files", map[string]string{"enbw.csv": csvBody}, nil, c)
	if resp.status != http.StatusOK {
		t.Fatalf("re-preview status = %d: %s", resp.status, body)
	}
	if err := json.Unmarshal([]byte(body), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Items[0].Status != "already_imported" || preview.Items[1].Status != "already_imported" {
		t.Errorf("re-preview statuses = %s, %s; want already_imported", preview.Items[0].Status, preview.Items[1].Status)
	}

	// A different receipt targeting car2's charge (which now has a cost) is flagged as conflict.
	conflictCSV := "billing_period_start,gross_amount,currency_code,billed_quantity_kwh\n2026-09-28T12:02:00Z,19.00,EUR,32.1\n"
	resp, body = postMultipart(t, previewURL, "files", map[string]string{"new.csv": conflictCSV}, nil, c)
	if resp.status != http.StatusOK {
		t.Fatalf("conflict preview status = %d: %s", resp.status, body)
	}
	if err := json.Unmarshal([]byte(body), &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Items) != 1 || preview.Items[0].Status != "conflict" {
		t.Fatalf("conflict preview = %s", body)
	}

	// Applying without replace fails with 409 charge_has_cost; with replace=true succeeds.
	conflictReq := `{"items":[{"vehicle_id":"` + car2 + `","charge_id":"` + dcAt.UTC().Format(idFormat) + `","amount_minor":1900,"energy_kwh":32.1,"note":"Updated","fingerprint":"` + preview.Items[0].Fingerprint + `","replace":false}]}`
	resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", conflictReq, c)
	if resp.status != http.StatusConflict {
		t.Errorf("conflict without replace = %d %s, want 409", resp.status, body)
	}
	wantError(t, body, codeChargeHasCost)

	replaceReq := strings.Replace(conflictReq, `"replace":false`, `"replace":true`, 1)
	resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", replaceReq, c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"replaced":1`) {
		t.Errorf("conflict with replace = %d %s, want 200 replaced:1", resp.status, body)
	}

	// Applying the same fingerprint again to another charge fails with 409 duplicate_receipt.
	dupFPReq := `{"items":[{"vehicle_id":"` + car + `","charge_id":"` + night + `","amount_minor":500,"energy_kwh":null,"note":null,"fingerprint":"` + preview.Items[0].Fingerprint + `","replace":false}]}`
	resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", dupFPReq, c)
	if resp.status != http.StatusConflict {
		t.Errorf("duplicate fingerprint = %d %s, want 409", resp.status, body)
	}
	wantError(t, body, codeDuplicateReceipt)

	// Editing an imported cost's note via PUT /cost preserves its receipt fingerprint.
	putCostURL := e.api.URL + "/api/v1/vehicles/" + car2 + "/charges/" + dcAt.UTC().Format(idFormat) + "/cost"
	resp, body = do(t, noFollow(), http.MethodPut, putCostURL, "application/json", `{"amount_minor":1900,"energy_kwh":32.1,"note":"Edited note"}`, c)
	if resp.status != http.StatusOK {
		t.Fatalf("put cost status = %d: %s", resp.status, body)
	}
	resp, body = postMultipart(t, previewURL, "files", map[string]string{"new.csv": conflictCSV}, nil, c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"already_imported"`) {
		t.Errorf("preview after manual note edit = %d %s, want already_imported", resp.status, body)
	}

	// Transferring a fingerprint in one batch (item 1 replaces car2 with a new fp, item 2
	// reuses car2's freed fp on night) succeeds in batch order.
	transferReq := `{"items":[
		{"vehicle_id":"` + car2 + `","charge_id":"` + dcAt.UTC().Format(idFormat) + `","amount_minor":1900,"energy_kwh":32.1,"note":"Reassigned","fingerprint":"fp-replacement","replace":true},
		{"vehicle_id":"` + car + `","charge_id":"` + night + `","amount_minor":500,"energy_kwh":null,"note":null,"fingerprint":"` + preview.Items[0].Fingerprint + `","replace":false}
	]}`
	resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", transferReq, c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"applied":2`) || !strings.Contains(body, `"replaced":1`) {
		t.Errorf("batch fingerprint transfer = %d %s, want 200 applied:2 replaced:1", resp.status, body)
	}
}

func TestReceiptErrorsAndSecurity(t *testing.T) {
	e, c := readerEnv(t)
	previewURL := e.api.URL + "/api/v1" + receiptPreviewPath
	applyURL := e.api.URL + "/api/v1" + receiptApplyPath
	validCSV := "billing_period_start,gross_amount,currency_code\n2026-09-28,10.00,EUR\n"
	validApply := `{"items":[{"vehicle_id":"` + car + `","charge_id":"` + night + `","amount_minor":500,"energy_kwh":null,"note":null,"fingerprint":null,"replace":false}]}`

	t.Run("401 without session", func(t *testing.T) {
		resp, _ := postMultipart(t, previewURL, "files", map[string]string{"a.csv": validCSV}, nil)
		if resp.status != http.StatusUnauthorized {
			t.Errorf("preview 401 = %d", resp.status)
		}
		resp, _ = do(t, noFollow(), http.MethodPost, applyURL, "application/json", validApply)
		if resp.status != http.StatusUnauthorized {
			t.Errorf("apply 401 = %d", resp.status)
		}
	})

	t.Run("403 with NoCosts limit", func(t *testing.T) {
		e.server.Limits = &historyLimit{account: account, noCosts: true}
		defer func() { e.server.Limits = nil }()
		resp, body := postMultipart(t, previewURL, "files", map[string]string{"a.csv": validCSV}, nil, c)
		if resp.status != http.StatusForbidden {
			t.Errorf("preview NoCosts = %d %s", resp.status, body)
		}
		wantError(t, body, codeFeatureUnavailable)
		resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", validApply, c)
		if resp.status != http.StatusForbidden {
			t.Errorf("apply NoCosts = %d %s", resp.status, body)
		}
		wantError(t, body, codeFeatureUnavailable)
	})

	t.Run("415 wrong media type", func(t *testing.T) {
		resp, _ := do(t, noFollow(), http.MethodPost, previewURL, "application/json", `{}`, c)
		if resp.status != http.StatusUnsupportedMediaType {
			t.Errorf("preview non-multipart = %d, want 415", resp.status)
		}
		resp, _ = do(t, noFollow(), http.MethodPost, applyURL, "text/plain", "plain", c)
		if resp.status != http.StatusUnsupportedMediaType {
			t.Errorf("apply non-json = %d, want 415", resp.status)
		}
	})

	t.Run("400 validation errors on preview", func(t *testing.T) {
		resp, body := postMultipart(t, previewURL+"?tz=Mars/Olympus", "files", map[string]string{"a.csv": validCSV}, nil, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("bad tz = %d %s", resp.status, body)
		}
		wantError(t, body, codeInvalidParameter)
		resp, body = postMultipart(t, previewURL, "files", map[string]string{"a.csv": validCSV}, map[string]string{"extra": "1"}, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("extra form field = %d %s", resp.status, body)
		}
		wantError(t, body, codeInvalidBody)
		resp, body = postMultipart(t, previewURL, "wrong", map[string]string{"a.csv": validCSV}, nil, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("wrong file field = %d %s", resp.status, body)
		}
		wantError(t, body, codeInvalidBody)
		resp, body = postMultipart(t, previewURL, "files", map[string]string{"bad.csv": "foo,bar\n1,2\n"}, nil, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("invalid csv = %d %s", resp.status, body)
		}
		wantError(t, body, codeInvalidFile)

		// Invalid rows count towards the aggregate 2,000-row upload cap across files.
		manyInvalid := "billing_period_start,gross_amount,currency_code\n" + strings.Repeat("2026-09-28,bad,EUR\n", 1001)
		resp, body = postMultipart(t, previewURL, "files", map[string]string{"a.csv": manyInvalid, "b.csv": manyInvalid}, nil, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("aggregate invalid rows cap = %d %s", resp.status, body)
		}
		wantError(t, body, codeInvalidFile)
	})

	t.Run("400, 404, 409 validation errors on apply", func(t *testing.T) {
		// Duplicate target charge in same apply request (sub-microsecond + mixed-case UUID) -> 400
		dupTarget := `{"items":[
			{"vehicle_id":"` + car + `","charge_id":"` + night + `","amount_minor":500,"energy_kwh":null,"note":null,"fingerprint":null,"replace":false},
			{"vehicle_id":"` + strings.ToUpper(car) + `","charge_id":"2026-09-28T04:00:00.000000001Z","amount_minor":600,"energy_kwh":null,"note":null,"fingerprint":null,"replace":true}
		]}`
		resp, body := do(t, noFollow(), http.MethodPost, applyURL, "application/json", dupTarget, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("dup target = %d %s", resp.status, body)
		}
		wantError(t, body, codeInvalidBody)
		// Duplicate fingerprint in same apply request -> 400
		dupFP := `{"items":[
			{"vehicle_id":"` + car + `","charge_id":"` + night + `","amount_minor":500,"energy_kwh":null,"note":null,"fingerprint":"same-fp","replace":false},
			{"vehicle_id":"` + car + `","charge_id":"` + evening + `","amount_minor":600,"energy_kwh":null,"note":null,"fingerprint":"same-fp","replace":false}
		]}`
		resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", dupFP, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("dup fp = %d %s", resp.status, body)
		}
		wantError(t, body, codeInvalidBody)
		// NUL character in note -> 400
		nulNote := `{"items":[{"vehicle_id":"` + car + `","charge_id":"` + night + `","amount_minor":500,"energy_kwh":null,"note":"bad\u0000note","fingerprint":null,"replace":false}]}`
		resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", nulNote, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("nul note = %d %s", resp.status, body)
		}
		wantError(t, body, codeInvalidBody)
		// Unknown vehicle -> 404
		badVeh := `{"items":[{"vehicle_id":"not-a-uuid","charge_id":"` + night + `","amount_minor":500,"energy_kwh":null,"note":null,"fingerprint":null,"replace":false}]}`
		resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", badVeh, c)
		if resp.status != http.StatusNotFound {
			t.Errorf("bad vehicle = %d %s", resp.status, body)
		}
		wantError(t, body, codeNotFound)
		// Imported charge -> 409 imported_charge
		impCharge := `{"items":[{"vehicle_id":"` + car + `","charge_id":"teslamate:42","amount_minor":500,"energy_kwh":null,"note":null,"fingerprint":null,"replace":false}]}`
		resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", impCharge, c)
		if resp.status != http.StatusConflict {
			t.Errorf("imported charge = %d %s", resp.status, body)
		}
		wantError(t, body, codeImportedCharge)
	})

	t.Run("history limit hides older charges in preview and apply", func(t *testing.T) {
		e.server.Limits = &historyLimit{account: account, from: h(12, 0)}
		defer func() { e.server.Limits = nil }()
		// night charge ended before 12:00 -> hidden in preview & 404 on apply
		nightCSV := "billing_period_start,gross_amount,currency_code\n2026-09-28T04:00:00Z,5.00,EUR\n"
		resp, body := postMultipart(t, previewURL, "files", map[string]string{"n.csv": nightCSV}, nil, c)
		if resp.status != http.StatusOK || !strings.Contains(body, `"unmatched"`) {
			t.Errorf("hidden preview = %d %s, want unmatched", resp.status, body)
		}
		resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", validApply, c)
		if resp.status != http.StatusNotFound {
			t.Errorf("hidden apply = %d %s, want 404", resp.status, body)
		}
	})

	t.Run("500 internal error from store", func(t *testing.T) {
		e.reader.costErr = errors.New("db down")
		defer func() { e.reader.costErr = nil }()
		resp, _ := postMultipart(t, previewURL, "files", map[string]string{"a.csv": validCSV}, nil, c)
		if resp.status != http.StatusInternalServerError {
			t.Errorf("preview 500 = %d", resp.status)
		}
		resp, _ = do(t, noFollow(), http.MethodPost, applyURL, "application/json", validApply, c)
		if resp.status != http.StatusInternalServerError {
			t.Errorf("apply 500 = %d", resp.status)
		}
	})
}

func TestReceiptIdenticalFlatFeeLines(t *testing.T) {
	e, c := readerEnv(t)
	previewURL := e.api.URL + "/api/v1" + receiptPreviewPath
	applyURL := e.api.URL + "/api/v1" + receiptApplyPath

	// Two identical date-only flat-fee sessions without kWh on one statement, on a day
	// where the car recorded two charges (night and evening).
	flatCSV := strings.Join([]string{
		"billing_period_start,gross_amount,currency_code,seller_name",
		"2026-09-28,5.00,EUR,FlatCharge",
		"2026-09-28,5.00,EUR,FlatCharge",
	}, "\n")

	type previewResp struct {
		Items []struct {
			Row         int    `json:"row"`
			Status      string `json:"status"`
			Fingerprint string `json:"fingerprint"`
			Candidates  []struct {
				VehicleID string `json:"vehicle_id"`
				ChargeID  string `json:"charge_id"`
			} `json:"candidates"`
		} `json:"items"`
	}

	// Upload two copies with the exact same filename: first file's two rows get distinct
	// occurrence fingerprints (both ambiguous across the two charges), while the duplicate
	// second file resets occurrence to 0 and is caught as already_imported.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for range 2 {
		fw, err := mw.CreateFormFile("files", "flat.csv")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(flatCSV)); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	resp, body := do(t, noFollow(), http.MethodPost, previewURL, mw.FormDataContentType(), buf.String(), c)
	if resp.status != http.StatusOK {
		t.Fatalf("duplicate-file preview status = %d: %s", resp.status, body)
	}
	var dupPrev previewResp
	if err := json.Unmarshal([]byte(body), &dupPrev); err != nil {
		t.Fatal(err)
	}
	if len(dupPrev.Items) != 4 {
		t.Fatalf("duplicate-file preview items = %d, want 4", len(dupPrev.Items))
	}
	if dupPrev.Items[0].Status != "ambiguous" || dupPrev.Items[1].Status != "ambiguous" ||
		dupPrev.Items[2].Status != "already_imported" || dupPrev.Items[3].Status != "already_imported" {
		t.Fatalf("duplicate-file statuses = [%s %s %s %s], want [ambiguous ambiguous already_imported already_imported]",
			dupPrev.Items[0].Status, dupPrev.Items[1].Status, dupPrev.Items[2].Status, dupPrev.Items[3].Status)
	}
	if dupPrev.Items[0].Fingerprint == dupPrev.Items[1].Fingerprint {
		t.Fatal("identical rows in one file must have distinct fingerprints")
	}

	// Apply both occurrences to the two charges of that day.
	applyReq := `{"items":[
		{"vehicle_id":"` + car + `","charge_id":"` + night + `","amount_minor":500,"energy_kwh":null,"note":"FlatCharge","fingerprint":"` + dupPrev.Items[0].Fingerprint + `","replace":false},
		{"vehicle_id":"` + car + `","charge_id":"` + evening + `","amount_minor":500,"energy_kwh":null,"note":"FlatCharge","fingerprint":"` + dupPrev.Items[1].Fingerprint + `","replace":false}
	]}`
	resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", applyReq, c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"applied":2`) {
		t.Fatalf("apply both flat-fee lines = %d %s, want 200 applied:2", resp.status, body)
	}

	// Re-uploading the single statement now flags both occurrences as already_imported.
	resp, body = postMultipart(t, previewURL, "files", map[string]string{"flat.csv": flatCSV}, nil, c)
	if resp.status != http.StatusOK {
		t.Fatalf("re-preview status = %d: %s", resp.status, body)
	}
	var rePrev previewResp
	if err := json.Unmarshal([]byte(body), &rePrev); err != nil {
		t.Fatal(err)
	}
	if len(rePrev.Items) != 2 || rePrev.Items[0].Status != "already_imported" || rePrev.Items[1].Status != "already_imported" {
		t.Errorf("re-preview = %+v, want both already_imported", rePrev.Items)
	}
}

func TestReceiptPreviewFacturXXMLAndPDF(t *testing.T) {
	e, c := readerEnv(t)
	previewURL := e.api.URL + "/api/v1" + receiptPreviewPath
	applyURL := e.api.URL + "/api/v1" + receiptApplyPath

	xmlBody := `<?xml version="1.0" encoding="UTF-8"?>
<rsm:CrossIndustryInvoice
  xmlns:rsm="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100"
  xmlns:ram="urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100"
  xmlns:udt="urn:un:unece:uncefact:data:standard:UnqualifiedDataType:100">
  <rsm:ExchangedDocument>
    <ram:ID>INV-99</ram:ID>
    <ram:TypeCode>380</ram:TypeCode>
    <ram:IssueDateTime><udt:DateTimeString format="102">20260930</udt:DateTimeString></ram:IssueDateTime>
  </rsm:ExchangedDocument>
  <rsm:SupplyChainTradeTransaction>
    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>1</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>Evening top-up</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode="KWH">30.0</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:ApplicableTradeTax><ram:RateApplicablePercent>19</ram:RateApplicablePercent></ram:ApplicableTradeTax>
        <ram:BillingSpecifiedPeriod>
          <ram:StartDateTime><udt:DateTimeString>2026-09-28T18:30:00Z</udt:DateTimeString></ram:StartDateTime>
          <ram:EndDateTime><udt:DateTimeString>2026-09-28T22:00:00Z</udt:DateTimeString></ram:EndDateTime>
        </ram:BillingSpecifiedPeriod>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>5.46</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>
    <ram:ApplicableHeaderTradeAgreement>
      <ram:SellerTradeParty><ram:Name>Home tariff</ram:Name></ram:SellerTradeParty>
    </ram:ApplicableHeaderTradeAgreement>
    <ram:ApplicableHeaderTradeSettlement>
      <ram:InvoiceCurrencyCode>EUR</ram:InvoiceCurrencyCode>
      <ram:SpecifiedTradeSettlementHeaderMonetarySummation>
        <ram:GrandTotalAmount>6.50</ram:GrandTotalAmount>
      </ram:SpecifiedTradeSettlementHeaderMonetarySummation>
    </ram:ApplicableHeaderTradeSettlement>
  </rsm:SupplyChainTradeTransaction>
</rsm:CrossIndustryInvoice>`

	// 1. Standalone Factur-X XML matches car1's evening charge with row 1.
	resp, body := postMultipart(t, previewURL, "files", map[string]string{"factur-x.xml": xmlBody}, nil, c)
	if resp.status != http.StatusOK {
		t.Fatalf("xml preview status = %d: %s", resp.status, body)
	}
	var preview struct {
		Items []struct {
			Row         int    `json:"row"`
			Status      string `json:"status"`
			Fingerprint string `json:"fingerprint"`
			Line        struct {
				GrossAmountMinor int64 `json:"gross_amount_minor"`
			} `json:"line"`
			Candidates []struct {
				VehicleID string `json:"vehicle_id"`
				ChargeID  string `json:"charge_id"`
			} `json:"candidates"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Items) != 1 || preview.Items[0].Row != 1 || preview.Items[0].Status != "matched" || preview.Items[0].Line.GrossAmountMinor != 650 {
		t.Fatalf("xml preview = %+v", preview.Items)
	}

	// Apply the XML line.
	applyReq := fmt.Sprintf(`{"items":[{"vehicle_id":%q,"charge_id":%q,"amount_minor":650,"energy_kwh":30,"note":"Home tariff — Evening top-up","fingerprint":%q,"replace":false}]}`,
		preview.Items[0].Candidates[0].VehicleID,
		preview.Items[0].Candidates[0].ChargeID,
		preview.Items[0].Fingerprint,
	)
	resp, body = do(t, noFollow(), http.MethodPost, applyURL, "application/json", applyReq, c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"applied":1`) {
		t.Fatalf("apply xml = %d %s", resp.status, body)
	}

	// 2. Uploading the same invoice wrapped in a PDF/A-3 deduplicates as already_imported.
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write([]byte(xmlBody)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n")
	fmt.Fprintf(&pdf, "12 0 obj\n<< /Type /EmbeddedFile /Subtype /text#2Fxml /Filter /FlateDecode /Length %d >>\nstream\n", zbuf.Len())
	pdf.Write(zbuf.Bytes())
	pdf.WriteString("\nendstream\nendobj\n11 0 obj\n<< /Type /Filespec /F (factur-x.xml) /EF << /F 12 0 R >> >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")

	resp, body = postMultipart(t, previewURL, "files", map[string]string{"invoice.pdf": pdf.String()}, nil, c)
	if resp.status != http.StatusOK {
		t.Fatalf("pdf preview status = %d: %s", resp.status, body)
	}
	if err := json.Unmarshal([]byte(body), &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Items) != 1 || preview.Items[0].Status != "already_imported" {
		t.Fatalf("pdf re-preview = %+v, want already_imported", preview.Items)
	}

	// 3. A plain PDF without embedded Factur-X XML returns 400 invalid_file.
	plainPDF := "%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n"
	resp, body = postMultipart(t, previewURL, "files", map[string]string{"plain.pdf": plainPDF}, nil, c)
	if resp.status != http.StatusBadRequest {
		t.Fatalf("plain pdf status = %d %s, want 400", resp.status, body)
	}
	wantError(t, body, codeInvalidFile)
}
