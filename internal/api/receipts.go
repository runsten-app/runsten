package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
	"runsten/internal/receipt"
)

const (
	receiptPreviewPath = "/charge-costs/receipts/preview"
	receiptApplyPath   = "/charge-costs/receipts/apply"
	// maxReceiptUpload bounds the total multipart upload of a receipt preview: enough for
	// multi-file Factur-X / ZUGFeRD PDFs as well as large CSV or XML statements.
	maxReceiptUpload = 32 << 20
	maxReceiptFiles  = 50
)

type receiptMatchStatusJSON string

// Schema lists the preview match statuses.
func (receiptMatchStatusJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(
		core.ReceiptMatched,
		core.ReceiptAmbiguous,
		core.ReceiptUnmatched,
		core.ReceiptUnavailable,
		core.ReceiptAlreadyImported,
		core.ReceiptConflict,
		core.ReceiptCurrencyMismatch,
	)
}

type receiptPreviewFiles struct {
	Files []huma.FormFile `form:"files" required:"true" doc:"One or more charging receipt or monthly statement files: Runsten EN 16931 CSV (RFC 4180, UTF-8), standalone Factur-X / ZUGFeRD EN 16931 CII XML, or Factur-X / ZUGFeRD PDF/A-3 with embedded CII XML."`
}

type receiptPreviewInput struct {
	TZ      string `query:"tz" doc:"IANA time zone used to interpret date-only (YYYY-MM-DD) receipt lines; defaults to UTC." example:"Europe/Berlin"`
	RawBody huma.MultipartFormFiles[receiptPreviewFiles]
}

type receiptLineJSON struct {
	BillingPeriodStart         string   `json:"billing_period_start" doc:"Start of the billed charging session: RFC 3339 in UTC when timestamped, or YYYY-MM-DD when date-only." example:"2026-09-28T16:30:00Z"`
	BillingPeriodStartDateOnly bool     `json:"billing_period_start_date_only" doc:"True when billing_period_start carried a calendar date only (YYYY-MM-DD)."`
	BillingPeriodEnd           *string  `json:"billing_period_end" doc:"End of the billed charging session, in the same format; null when omitted."`
	BillingPeriodEndDateOnly   bool     `json:"billing_period_end_date_only" doc:"True when billing_period_end carried a calendar date only (YYYY-MM-DD)."`
	GrossAmount                float64  `json:"gross_amount" minimum:"0" doc:"Gross amount paid (taxes included), in major units of currency_code."`
	GrossAmountMinor           int64    `json:"gross_amount_minor" minimum:"0" doc:"Gross amount paid in minor units of currency_code, rounded to the currency's ISO 4217 minor digits (2 when the currency is not among Runsten's accepted ones)."`
	CurrencyCode               string   `json:"currency_code" minLength:"3" maxLength:"3" doc:"ISO 4217 currency code from the receipt." example:"EUR"`
	BilledQuantityKWh          *float64 `json:"billed_quantity_kwh" doc:"Billed grid energy in kWh from the receipt; null when omitted."`
	SellerName                 *string  `json:"seller_name" doc:"Seller or charging provider name from the receipt; null when omitted."`
	DeliveryLocation           *string  `json:"delivery_location" doc:"Station or address text from the receipt; null when omitted."`
	LineNote                   *string  `json:"line_note" doc:"Line note from the receipt; null when omitted."`
	Note                       *string  `json:"note" doc:"Combined note ready to store on charge_costs (seller_name and line_note, capped at 500 characters); null when both are empty."`
}

type receiptExistingCostJSON struct {
	AmountMinor int64    `json:"amount_minor" minimum:"0" doc:"Existing entered amount, in minor units of the account's currency."`
	EnergyKWh   *float64 `json:"energy_kwh" doc:"Existing entered billed energy; null when none was entered."`
	Note        *string  `json:"note" doc:"Existing entered note; null when empty."`
}

type receiptCandidateJSON struct {
	VehicleID           string                        `json:"vehicle_id" format:"uuid" doc:"The ID of the vehicle the charge belongs to."`
	ChargeID            string                        `json:"charge_id" doc:"The derived charge's ID (its detection time), to pass back to POST /charge-costs/receipts/apply." example:"2026-09-28T18:30:00.000000Z"`
	Reconstructed       bool                          `json:"reconstructed"`
	Start               boundsJSON                    `json:"start"`
	End                 boundsJSON                    `json:"end"`
	Type                null[chargeTypeJSON]          `json:"type"`
	EnergyGridKWh       *float64                      `json:"energy_grid_kwh" doc:"The charge's grid-side energy used for matching: the grid share of a complete split or, without attribution, the selected charger total, then the maker's energy_grid_kwh, else the battery energy over the charge's efficiency (the place's or default_efficiency); null when unknown."`
	EnergyGridEstimated bool                          `json:"energy_grid_estimated" doc:"True for a locally estimated split or an efficiency estimate."`
	Place               null[placeRefJSON]            `json:"place"`
	Address             *string                       `json:"address"`
	ExistingCost        null[receiptExistingCostJSON] `json:"existing_cost" doc:"The entered cost already attached to this charge, if any; null otherwise."`
}

type receiptPreviewItemJSON struct {
	File        string                 `json:"file" doc:"Name of the uploaded file the row came from."`
	Row         int                    `json:"row" minimum:"1" doc:"1-based row or line number in the uploaded file (CSV header is row 1; XML lines start at 1)."`
	Status      receiptMatchStatusJSON `json:"status" doc:"matched: unique derived charge without an entered cost. ambiguous: multiple candidate charges fit, or two lines claim the same charge. unmatched: no derived charge fits. unavailable: charger readings could not be checked. Retry this line before applying it. already_imported: fingerprint already recorded on an entered cost (or duplicated earlier in this upload). conflict: unique derived charge already takes an entered cost. currency_mismatch: currency_code differs from the account's currency (or the account has no currency set)."`
	Fingerprint string                 `json:"fingerprint" minLength:"64" maxLength:"64" doc:"Deterministic deduplication fingerprint for this line, to send back on apply."`
	Line        receiptLineJSON        `json:"line"`
	Candidates  []receiptCandidateJSON `json:"candidates" nullable:"false" doc:"Matched charge (for matched and conflict), or candidate charges ordered best-fit first (for ambiguous and currency_mismatch); empty otherwise."`
}

type receiptInvalidRowJSON struct {
	File    string `json:"file"`
	Row     int    `json:"row" minimum:"1"`
	Message string `json:"message" minLength:"1"`
}

type receiptPreviewJSON struct {
	Currency    null[currencyCodeJSON]   `json:"currency" doc:"The account's currency; null until set."`
	Items       []receiptPreviewItemJSON `json:"items" nullable:"false"`
	InvalidRows []receiptInvalidRowJSON  `json:"invalid_rows" nullable:"false" doc:"Rows or lines of an otherwise valid receipt whose values could not be parsed."`
}

type receiptApplyItemJSON struct {
	VehicleID   string   `json:"vehicle_id" doc:"The ID of the vehicle of the charge."`
	ChargeID    string   `json:"charge_id" doc:"The ID of the derived charge to attach the cost to." example:"2026-09-28T18:30:00.000000Z"`
	AmountMinor int64    `json:"amount_minor" minimum:"0" maximum:"1000000000" doc:"Gross amount paid (taxes included), in minor units of the account's currency."`
	EnergyKWh   *float64 `json:"energy_kwh" exclusiveMinimum:"0" maximum:"500" doc:"Billed grid energy from the receipt; null when unknown."`
	Note        *string  `json:"note" maxLength:"500" doc:"Note to store with the entered cost; null or empty for none."`
	Fingerprint *string  `json:"fingerprint" minLength:"1" maxLength:"128" doc:"Deduplication fingerprint returned by preview; null to store without one."`
	Replace     bool     `json:"replace" doc:"When true, replaces an existing entered cost on the charge; when false, an existing entered cost fails with 409 charge_has_cost."`
}

type receiptApplyBodyJSON struct {
	Items []receiptApplyItemJSON `json:"items" nullable:"false" minItems:"1" maxItems:"2000" doc:"Confirmed receipt-to-charge cost assignments to write atomically."`
}

type receiptApplyInput struct {
	Body receiptApplyBodyJSON
}

type receiptApplyResultJSON struct {
	Applied  int `json:"applied" minimum:"0" doc:"Total entered costs written (new and replaced)."`
	Replaced int `json:"replaced" minimum:"0" doc:"How many of applied replaced an existing entered cost."`
}

func (s *Server) previewReceiptImport(ctx context.Context, in *receiptPreviewInput) (*body[receiptPreviewJSON], error) {
	files := in.RawBody.Data().Files
	defer func() {
		for _, f := range files {
			if f.IsSet {
				_ = f.Close()
			}
		}
	}()
	loc := time.UTC
	if in.TZ != "" {
		var err error
		if loc, err = time.LoadLocation(in.TZ); err != nil {
			return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "tz: unknown time zone")
		}
	}
	for name := range in.RawBody.Form.File {
		if name != "files" {
			return nil, apiError(http.StatusBadRequest, codeInvalidBody, "unknown field "+strconv.Quote(name))
		}
	}
	for name := range in.RawBody.Form.Value {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "unknown field "+strconv.Quote(name))
	}
	if len(files) == 0 {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "at least one file is required")
	}
	if len(files) > maxReceiptFiles {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "more than "+strconv.Itoa(maxReceiptFiles)+" files")
	}

	var lines []core.ReceiptLine
	invalid := []receiptInvalidRowJSON{}
	for fi, f := range files {
		res, err := receipt.Read(f.Filename, f)
		if err != nil {
			var fe *receipt.FormatError
			if errors.As(err, &fe) {
				return nil, apiError(http.StatusBadRequest, codeInvalidFile, fe.Error())
			}
			return nil, s.internal("receipt file not read", err)
		}
		for j := range res.Lines {
			res.Lines[j].FileIndex = fi
		}
		lines = append(lines, res.Lines...)
		for _, re := range res.Errors {
			invalid = append(invalid, receiptInvalidRowJSON{File: re.File, Row: re.Row, Message: re.Message})
		}
	}
	if len(lines)+len(invalid) > receipt.MaxRows {
		return nil, apiError(http.StatusBadRequest, codeInvalidFile, "more than "+strconv.Itoa(receipt.MaxRows)+" rows across the uploaded files")
	}

	params := core.DefaultReceiptMatchParams()
	params.Location = loc
	from, to, _ := core.ReceiptWindow(lines, params)

	acc := sessionFrom(ctx).AccountID
	l, err := s.limitsOf(ctx, acc)
	if err != nil {
		return nil, err
	}
	data, err := s.Costs.ReceiptMatchData(ctx, acc, from, to)
	if err != nil {
		return nil, s.internal("receipt match data not read", err)
	}

	// Keep only charges visible under the account's history limit, and resolve addresses
	// for positions outside every place.
	visible := make([]ReceiptChargeCandidate, 0, len(data.Candidates))
	positions := make([]core.Value[core.Position], 0, len(data.Candidates))
	for _, c := range data.Candidates {
		if l.hides(c.Charge.Start, c.Charge.End) {
			continue
		}
		visible = append(visible, c)
		positions = append(positions, c.Charge.Position)
	}
	book := s.addresses(ctx, data.Places, positions...)

	coreCands := make([]core.ReceiptCandidate, len(visible))
	for i, c := range visible {
		var addr string
		if a := book.of(c.Charge.Position); a != nil {
			addr = *a
		}
		coreCands[i] = core.ReceiptCandidate{
			VehicleID: c.VehicleID,
			Charge:    c.Charge,
			Entered:   c.Entered,
			Address:   addr,
		}
	}

	pr := core.Pricing{Currency: data.Currency, Places: data.Places, Params: s.CostParams}
	matches := core.MatchReceipts(pr, lines, coreCands, data.Fingerprints, params)

	items := make([]receiptPreviewItemJSON, len(matches))
	for i, m := range matches {
		cands := make([]receiptCandidateJSON, len(m.Candidates))
		for k, mc := range m.Candidates {
			ch := mc.Candidate.Charge
			placeRef := nullOf(mc.Place, placeRefOf)
			var addr *string
			if !placeRef.ok && mc.Candidate.Address != "" {
				a := mc.Candidate.Address
				addr = &a
			}
			var existing null[receiptExistingCostJSON]
			if mc.Candidate.Entered.OK {
				e := mc.Candidate.Entered.V
				existing = known(receiptExistingCostJSON{
					AmountMinor: e.AmountMinor,
					EnergyKWh:   opt(e.EnergyKWh, same),
					Note:        optNonEmpty(e.Note),
				})
			}
			cands[k] = receiptCandidateJSON{
				VehicleID:           mc.Candidate.VehicleID,
				ChargeID:            ch.DetectedAt.UTC().Format(idFormat),
				Reconstructed:       ch.Reconstructed,
				Start:               boundsJSON(ch.Start),
				End:                 boundsJSON(ch.End),
				Type:                nullOf(ch.Type, text[core.ChargeType, chargeTypeJSON]),
				EnergyGridKWh:       opt(mc.ExpectedGridKWh, same),
				EnergyGridEstimated: mc.ExpectedGridEstimated,
				Place:               placeRef,
				Address:             addr,
				ExistingCost:        existing,
			}
		}
		items[i] = receiptPreviewItemJSON{
			File:        m.Line.File,
			Row:         m.Line.Row,
			Status:      receiptMatchStatusJSON(m.Status),
			Fingerprint: m.Fingerprint,
			Line:        receiptLineOf(m.Line),
			Candidates:  cands,
		}
	}

	return respond(receiptPreviewJSON{
		Currency:    nullOf(data.Currency, func(c core.Currency) currencyCodeJSON { return currencyCodeJSON(c.Code) }),
		Items:       items,
		InvalidRows: invalid,
	}), nil
}

func receiptLineOf(l core.ReceiptLine) receiptLineJSON {
	var end *string
	endDateOnly := false
	if l.End.OK {
		s := l.End.V.String()
		end = &s
		endDateOnly = l.End.V.DateOnly
	}
	note := core.ReceiptNote(l.SellerName, l.LineNote, maxNoteChars)
	return receiptLineJSON{
		BillingPeriodStart:         l.Start.String(),
		BillingPeriodStartDateOnly: l.Start.DateOnly,
		BillingPeriodEnd:           end,
		BillingPeriodEndDateOnly:   endDateOnly,
		GrossAmount:                l.GrossMajor,
		GrossAmountMinor:           l.GrossMinor,
		CurrencyCode:               l.Currency,
		BilledQuantityKWh:          opt(l.BilledKWh, same),
		SellerName:                 optNonEmpty(l.SellerName),
		DeliveryLocation:           optNonEmpty(l.DeliveryLocation),
		LineNote:                   optNonEmpty(l.LineNote),
		Note:                       optNonEmpty(note),
	}
}

func optNonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Server) applyReceiptImport(ctx context.Context, in *receiptApplyInput) (*body[receiptApplyResultJSON], error) {
	acc := sessionFrom(ctx).AccountID
	l, err := s.limitsOf(ctx, acc)
	if err != nil {
		return nil, err
	}

	type targetKey struct {
		vehicle string
		at      time.Time
	}
	seenTargets := make(map[targetKey]bool, len(in.Body.Items))
	seenFPs := make(map[string]bool, len(in.Body.Items))
	items := make([]ReceiptApplyItem, len(in.Body.Items))

	for i, it := range in.Body.Items {
		if !uuidPattern.MatchString(it.VehicleID) {
			return nil, apiError(http.StatusNotFound, codeNotFound, "no such vehicle or charge")
		}
		vehicle := strings.ToLower(it.VehicleID)
		at, err := enteredChargeTime(it.ChargeID)
		if err != nil {
			return nil, err
		}
		tk := targetKey{vehicle: vehicle, at: at.UTC().Truncate(time.Microsecond)}
		if seenTargets[tk] {
			return nil, apiError(http.StatusBadRequest, codeInvalidBody, "items: duplicate charge target in the same request")
		}
		seenTargets[tk] = true

		cost := core.EnteredCost{
			ChargeDetectedAt: at.UTC(),
			AmountMinor:      it.AmountMinor,
		}
		if it.EnergyKWh != nil {
			cost.EnergyKWh = core.Value[float64]{V: *it.EnergyKWh, OK: true}
		}
		if it.Note != nil {
			if strings.ContainsRune(*it.Note, 0) {
				return nil, apiError(http.StatusBadRequest, codeInvalidBody, "items: note must not contain NUL characters")
			}
			cost.Note = *it.Note
		}
		if it.Fingerprint != nil && *it.Fingerprint != "" {
			if strings.ContainsRune(*it.Fingerprint, 0) {
				return nil, apiError(http.StatusBadRequest, codeInvalidBody, "items: fingerprint must not contain NUL characters")
			}
			if seenFPs[*it.Fingerprint] {
				return nil, apiError(http.StatusBadRequest, codeInvalidBody, "items: duplicate fingerprint in the same request")
			}
			seenFPs[*it.Fingerprint] = true
			cost.ImportFingerprint = *it.Fingerprint
		}
		if !l.HistoryFrom.IsZero() {
			p, found, err := s.Reader.FindCharge(ctx, acc, vehicle, EventRef{DetectedAt: at.UTC()})
			switch {
			case err != nil:
				return nil, s.internal("charge not read", err)
			case !found || l.hides(p.Charges[0].Start, p.Charges[0].End):
				return nil, apiError(http.StatusNotFound, codeNotFound, "no such vehicle or charge")
			}
		}
		items[i] = ReceiptApplyItem{
			VehicleID: vehicle,
			Cost:      cost,
			Replace:   it.Replace,
		}
	}

	res, err := s.Costs.ApplyReceiptCosts(ctx, acc, items)
	if err != nil {
		return nil, s.costError("receipt costs not applied", "no such vehicle or charge", err)
	}
	s.Log.Info("receipt costs applied", "account", acc, "applied", res.Applied, "replaced", res.Replaced)
	return respond(receiptApplyResultJSON(res)), nil
}

func (s *Server) registerReceipts(api huma.API) {
	const forbidden = errCrossOrigin + " " + errFeature
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "previewReceiptImport", Method: http.MethodPost, Path: receiptPreviewPath, Tags: []string{"costs"},
		Summary: "Preview matching of charging receipts or statements",
		Description: "Parses one or more charging receipt or monthly statement files (Runsten EN 16931 CSV, standalone " +
			"Factur-X / ZUGFeRD EN 16931 CII XML, or Factur-X / ZUGFeRD PDF/A-3 with embedded CII XML) and matches each line " +
			"against the derived charges of every vehicle in the account, without writing anything. Energy is checked against " +
			"each charge's grid-side energy (the grid share of a complete split or, without attribution, the selected charger total, then the maker's `energy_grid_kwh`, else battery energy over the charge's " +
			"efficiency). Returns each line's classification (`matched`, `ambiguous`, `unmatched`, `already_imported`, `conflict`, " +
			"`currency_mismatch`) with its candidate charges and deduplication fingerprint. At most 50 files, 32 MiB " +
			"together, and 2,000 rows.",
		Middlewares: huma.Middlewares{s.multipart(maxReceiptUpload, 0), s.requireCosts},
	}, "The preview of the uploaded receipt lines.", map[int]string{
		http.StatusBadRequest: "`invalid_parameter`: `tz` is not a valid IANA time zone. " +
			"`invalid_body`: not a multipart form with `files`, unknown form field, more than 50 files or 32 MiB. " +
			"`invalid_file`: a file is not a valid Runsten receipt CSV or Factur-X/ZUGFeRD XML/PDF, is encrypted, lacks an embedded Factur-X/ZUGFeRD XML invoice, has no data rows, or exceeds 2,000 rows.",
		http.StatusUnauthorized:         errUnauthorized,
		http.StatusForbidden:            forbidden,
		http.StatusUnsupportedMediaType: "`unsupported_media_type`: the body is not `multipart/form-data`.",
		http.StatusInternalServerError:  errInternal,
	}), s.previewReceiptImport)
	// huma leaves a multipart form open to extra fields; the handler refuses them.
	api.OpenAPI().Paths[receiptPreviewPath].Post.RequestBody.Content["multipart/form-data"].Schema.AdditionalProperties = false

	huma.Register(api, s.operation(huma.Operation{
		OperationID: "applyReceiptImport", Method: http.MethodPost, Path: receiptApplyPath, Tags: []string{"costs"},
		Summary: "Apply reviewed receipt costs to derived charges",
		Description: "Writes the confirmed receipt-to-charge entered costs atomically in one transaction: either every " +
			"item is written or none is. Each item stores its `fingerprint` on `charge_costs` so re-uploading the same " +
			"statement detects already imported lines; deleting the entered cost frees its fingerprint.",
		Middlewares: huma.Middlewares{s.requireJSON, s.requireCosts},
	}, "How many entered costs were written.", writeErrors(map[int]string{
		http.StatusForbidden: forbidden,
		http.StatusNotFound:  "`not_found`: a target vehicle or derived charge does not exist in the account.",
		http.StatusConflict: "`charge_has_cost`: a target charge already takes an entered cost and `replace` is false. " +
			"`duplicate_receipt`: a fingerprint was already imported for the account. " +
			"`imported_charge`: a target charge was imported and takes no entered cost.",
	})), s.applyReceiptImport)
}
