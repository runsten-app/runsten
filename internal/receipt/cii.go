package receipt

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"runsten/internal/core"
)

const ciiNamespacePrefix = "urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:"

// EN 16931 UN/CEFACT CrossIndustryInvoice (CII D16B) XML model used by Factur-X 1.0,
// ZUGFeRD 2.x (MINIMUM, BASIC WL, BASIC, EN 16931, EXTENDED), and XRechnung CII.
// Struct tags use unqualified local names so any namespace prefix (rsm/ram/udt/qdt or
// default namespace) decodes cleanly.
type ciiInvoice struct {
	XMLName           xml.Name       `xml:"CrossIndustryInvoice"`
	ExchangedDocument ciiDocument    `xml:"ExchangedDocument"`
	Transaction       ciiTransaction `xml:"SupplyChainTradeTransaction"`
}

type ciiDocument struct {
	ID            string           `xml:"ID"`
	TypeCode      string           `xml:"TypeCode"`
	IssueDateTime ciiDateTimeField `xml:"IssueDateTime"`
	Notes         []ciiNote        `xml:"IncludedNote"`
}

type ciiNote struct {
	Content string `xml:"Content"`
}

type ciiDateTimeField struct {
	DateTimeString *ciiDateTime `xml:"DateTimeString"`
}

type ciiDateTime struct {
	Format string `xml:"format,attr"`
	Value  string `xml:",chardata"`
}

type ciiPeriod struct {
	StartDateTime *ciiDateTimeField `xml:"StartDateTime"`
	EndDateTime   *ciiDateTimeField `xml:"EndDateTime"`
}

type ciiTransaction struct {
	Lines      []ciiLineItem       `xml:"IncludedSupplyChainTradeLineItem"`
	Agreement  ciiHeaderAgreement  `xml:"ApplicableHeaderTradeAgreement"`
	Delivery   ciiHeaderDelivery   `xml:"ApplicableHeaderTradeDelivery"`
	Settlement ciiHeaderSettlement `xml:"ApplicableHeaderTradeSettlement"`
}

type ciiHeaderAgreement struct {
	Seller ciiTradeParty `xml:"SellerTradeParty"`
}

type ciiHeaderDelivery struct {
	ShipTo         *ciiTradeParty       `xml:"ShipToTradeParty"`
	ActualDelivery *ciiSupplyChainEvent `xml:"ActualDeliverySupplyChainEvent"`
}

type ciiSupplyChainEvent struct {
	OccurrenceDateTime *ciiDateTimeField `xml:"OccurrenceDateTime"`
}

type ciiTradeParty struct {
	Name    string            `xml:"Name"`
	Address *ciiPostalAddress `xml:"PostalTradeAddress"`
}

type ciiPostalAddress struct {
	LineOne  string `xml:"LineOne"`
	CityName string `xml:"CityName"`
}

type ciiHeaderSettlement struct {
	CurrencyCode  string                  `xml:"InvoiceCurrencyCode"`
	TradeTaxes    []ciiTradeTax           `xml:"ApplicableTradeTax"`
	BillingPeriod *ciiPeriod              `xml:"BillingSpecifiedPeriod"`
	Summation     *ciiHeaderMonetaryTotal `xml:"SpecifiedTradeSettlementHeaderMonetarySummation"`
}

type ciiHeaderMonetaryTotal struct {
	GrandTotalAmount string `xml:"GrandTotalAmount"`
}

type ciiLineItem struct {
	Document   ciiLineDocument   `xml:"AssociatedDocumentLineDocument"`
	Product    ciiTradeProduct   `xml:"SpecifiedTradeProduct"`
	Delivery   ciiLineDelivery   `xml:"SpecifiedLineTradeDelivery"`
	Settlement ciiLineSettlement `xml:"SpecifiedLineTradeSettlement"`
}

type ciiLineDocument struct {
	LineID string    `xml:"LineID"`
	Notes  []ciiNote `xml:"IncludedNote"`
}

type ciiTradeProduct struct {
	Name string `xml:"Name"`
}

type ciiLineDelivery struct {
	BilledQuantity *ciiQuantity         `xml:"BilledQuantity"`
	ShipTo         *ciiTradeParty       `xml:"ShipToTradeParty"`
	ActualDelivery *ciiSupplyChainEvent `xml:"ActualDeliverySupplyChainEvent"`
}

type ciiQuantity struct {
	UnitCode string `xml:"unitCode,attr"`
	Value    string `xml:",chardata"`
}

type ciiLineSettlement struct {
	TradeTaxes    []ciiTradeTax         `xml:"ApplicableTradeTax"`
	BillingPeriod *ciiPeriod            `xml:"BillingSpecifiedPeriod"`
	Summation     *ciiLineMonetaryTotal `xml:"SpecifiedTradeSettlementLineMonetarySummation"`
}

type ciiTradeTax struct {
	CategoryCode          string `xml:"CategoryCode"`
	RateApplicablePercent string `xml:"RateApplicablePercent"`
}

type ciiLineMonetaryTotal struct {
	LineTotalAmount string `xml:"LineTotalAmount"`
}

// ReadCII reads a Factur-X / ZUGFeRD 2.x (EN 16931 CII XML) invoice or monthly charging
// statement into core.ReceiptLine values. Line net totals are converted to gross amounts
// using exact rational arithmetic with each line's VAT rate, and split energy + fee lines
// sharing the same explicit billing period and location are merged into one session.
func ReadCII(file string, r io.Reader) (Result, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxXMLBytes+1))
	if err != nil {
		return Result{}, fmt.Errorf("read receipt XML: %w", err)
	}
	if len(data) > MaxXMLBytes {
		return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("XML exceeds %d MiB", MaxXMLBytes>>20))}
	}
	// Strip an optional UTF-8 BOM.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(data)) == 0 {
		return Result{}, &FormatError{Reason: prefix(file, "file is empty")}
	}
	if !utf8.Valid(data) {
		return Result{}, &FormatError{Reason: prefix(file, "XML is not valid UTF-8")}
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return Result{}, &FormatError{Reason: prefix(file, "XML contains NUL character")}
	}

	rootLocal, rootSpace, err := sniffXMLRoot(data)
	if err != nil {
		return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("malformed XML: %v", err))}
	}
	if rootLocal != "CrossIndustryInvoice" || (rootSpace != "" && !strings.HasPrefix(rootSpace, ciiNamespacePrefix)) {
		return Result{}, &FormatError{Reason: prefix(file, "not an EN 16931 CrossIndustryInvoice (Factur-X / ZUGFeRD 2.x) document")}
	}

	var doc ciiInvoice
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	if err := dec.Decode(&doc); err != nil {
		return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("malformed XML: %v", err))}
	}
	if err := verifyTrailingXML(dec); err != nil {
		return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("malformed XML: %v", err))}
	}

	if strings.TrimSpace(doc.ExchangedDocument.TypeCode) == "381" {
		return Result{}, &FormatError{Reason: prefix(file, "credit notes (type 381) are not supported")}
	}

	currency := strings.ToUpper(strings.TrimSpace(doc.Transaction.Settlement.CurrencyCode))
	if !isISO4217(currency) {
		return Result{}, &FormatError{Reason: prefix(file, "missing or invalid InvoiceCurrencyCode (must be a 3-letter ISO 4217 code)")}
	}

	seller := strings.TrimSpace(doc.Transaction.Agreement.Seller.Name)
	headerLoc := formatTradePartyLocation(doc.Transaction.Delivery.ShipTo)
	headerPeriod, headerPeriodOK, headerPeriodErr := resolveHeaderPeriod(doc)
	headerVATFallback, hasHeaderVATFallback := resolveHeaderVATFallback(doc.Transaction.Settlement.TradeTaxes)

	var headerGrandTotal *big.Rat
	var headerGrandTotalErr error
	if doc.Transaction.Settlement.Summation != nil {
		rawGrand := strings.TrimSpace(doc.Transaction.Settlement.Summation.GrandTotalAmount)
		if rawGrand != "" {
			headerGrandTotal, headerGrandTotalErr = parseExactDecimal(rawGrand)
		}
	}

	// MINIMUM / BASIC WL profiles carry no line items: emit one session from the header.
	if len(doc.Transaction.Lines) == 0 {
		if headerGrandTotalErr != nil {
			return Result{}, &FormatError{Reason: prefix(file, "GrandTotalAmount: "+headerGrandTotalErr.Error())}
		}
		if headerGrandTotal == nil {
			return Result{}, &FormatError{Reason: prefix(file, "invoice has no line items and no grand total")}
		}
		if !headerPeriodOK {
			if headerPeriodErr != nil {
				return Result{}, &FormatError{Reason: prefix(file, "invoice date: "+headerPeriodErr.Error())}
			}
			return Result{}, &FormatError{Reason: prefix(file, "invoice has no billing period, delivery date, or issue date")}
		}
		minor, major, err := ratToAmount(headerGrandTotal, currency)
		if err != nil {
			return Result{}, &FormatError{Reason: prefix(file, "GrandTotalAmount: "+err.Error())}
		}
		return Result{
			Lines: []core.ReceiptLine{{
				File:             file,
				Row:              1,
				Start:            headerPeriod.start,
				End:              headerPeriod.end,
				GrossMinor:       minor,
				GrossMajor:       major,
				Currency:         currency,
				SellerName:       seller,
				DeliveryLocation: headerLoc,
				LineNote:         joinNotes(doc.ExchangedDocument.Notes),
			}},
		}, nil
	}

	if len(doc.Transaction.Lines) > MaxRows {
		return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("more than %d rows", MaxRows))}
	}

	type pendingSession struct {
		row            int
		lastRow        int
		start          core.ReceiptTime
		end            core.Value[core.ReceiptTime]
		explicitPeriod bool
		grossRat       *big.Rat
		billedKWh      core.Value[float64]
		location       string
		notes          []string
		seenNotes      map[string]struct{}
	}

	var out Result
	sessions := make([]pendingSession, 0, len(doc.Transaction.Lines))

	for i, item := range doc.Transaction.Lines {
		rowNum := i + 1

		period, explicitPeriod, err := resolveLinePeriod(item, headerPeriod, headerPeriodOK, headerPeriodErr)
		if err != nil {
			out.Errors = append(out.Errors, RowError{File: file, Row: rowNum, Message: err.Error()})
			continue
		}

		if item.Settlement.Summation == nil || strings.TrimSpace(item.Settlement.Summation.LineTotalAmount) == "" {
			out.Errors = append(out.Errors, RowError{File: file, Row: rowNum, Message: "LineTotalAmount is required"})
			continue
		}
		netRat, err := parseExactDecimal(strings.TrimSpace(item.Settlement.Summation.LineTotalAmount))
		if err != nil {
			out.Errors = append(out.Errors, RowError{File: file, Row: rowNum, Message: "LineTotalAmount: " + err.Error()})
			continue
		}

		vatRat, err := resolveLineVAT(item.Settlement.TradeTaxes, headerVATFallback, hasHeaderVATFallback)
		if err != nil {
			out.Errors = append(out.Errors, RowError{File: file, Row: rowNum, Message: "RateApplicablePercent: " + err.Error()})
			continue
		}

		grossRat := applyVAT(netRat, vatRat)
		if _, _, err := ratToAmount(grossRat, currency); err != nil {
			out.Errors = append(out.Errors, RowError{File: file, Row: rowNum, Message: "gross amount: " + err.Error()})
			continue
		}

		billedKWh, err := parseLineEnergy(item.Delivery.BilledQuantity)
		if err != nil {
			out.Errors = append(out.Errors, RowError{File: file, Row: rowNum, Message: err.Error()})
			continue
		}

		loc := formatTradePartyLocation(item.Delivery.ShipTo)
		if loc == "" {
			loc = headerLoc
		}
		note := combineLineNote(item.Product.Name, item.Document.Notes)

		// Merge split energy + fee lines that share the exact same explicit billing period
		// and delivery location. Two energy (KWH) lines are never merged because they
		// represent separate charging sessions.
		merged := false
		if explicitPeriod && len(sessions) > 0 {
			mergeIdx := -1
			if !period.start.DateOnly {
				// Exact timestamps identify one session even across non-adjacent lines,
				// provided strictly one pending session matches.
				matches := 0
				for j := len(sessions) - 1; j >= 0; j-- {
					s := &sessions[j]
					if s.explicitPeriod && samePeriod(s.start, s.end, period.start, period.end) &&
						sameLocation(s.location, loc) && (!s.billedKWh.OK || !billedKWh.OK) {
						mergeIdx = j
						matches++
						if matches > 1 {
							mergeIdx = -1
							break
						}
					}
				}
			} else {
				// Date-only lines only merge with an immediately preceding source row when
				// one line carries energy (KWH) and the other is a fee line without energy.
				last := &sessions[len(sessions)-1]
				if last.explicitPeriod && last.lastRow == rowNum-1 &&
					samePeriod(last.start, last.end, period.start, period.end) &&
					sameLocation(last.location, loc) && (last.billedKWh.OK != billedKWh.OK) {
					mergeIdx = len(sessions) - 1
				}
			}
			if mergeIdx >= 0 {
				target := &sessions[mergeIdx]
				target.lastRow = rowNum
				target.grossRat = new(big.Rat).Add(target.grossRat, grossRat)
				if !target.billedKWh.OK && billedKWh.OK {
					target.billedKWh = billedKWh
				}
				if target.location == "" && loc != "" {
					target.location = loc
				}
				if note != "" {
					target.notes = appendUniqueNote(target.notes, target.seenNotes, note)
				}
				merged = true
			}
		}

		if !merged {
			var notes []string
			seenNotes := make(map[string]struct{})
			if note != "" {
				notes = appendUniqueNote(notes, seenNotes, note)
			}
			sessions = append(sessions, pendingSession{
				row:            rowNum,
				lastRow:        rowNum,
				start:          period.start,
				end:            period.end,
				explicitPeriod: explicitPeriod,
				grossRat:       grossRat,
				billedKWh:      billedKWh,
				location:       loc,
				notes:          notes,
				seenNotes:      seenNotes,
			})
		}
	}

	// For a single-session invoice where every line decoded cleanly, snap to the header
	// GrandTotalAmount (BT-112) when present so invoice-level VAT rounding and single-session
	// allowances match the printed amount paid to the exact cent.
	if len(out.Errors) == 0 && len(sessions) == 1 && headerGrandTotal != nil && headerGrandTotalErr == nil {
		if _, _, err := ratToAmount(headerGrandTotal, currency); err == nil {
			sessions[0].grossRat = headerGrandTotal
		}
	}

	out.Lines = make([]core.ReceiptLine, 0, len(sessions))
	for _, s := range sessions {
		minor, major, err := ratToAmount(s.grossRat, currency)
		if err != nil {
			out.Errors = append(out.Errors, RowError{File: file, Row: s.row, Message: "gross amount: " + err.Error()})
			continue
		}
		out.Lines = append(out.Lines, core.ReceiptLine{
			File:             file,
			Row:              s.row,
			Start:            s.start,
			End:              s.end,
			GrossMinor:       minor,
			GrossMajor:       major,
			Currency:         currency,
			BilledKWh:        s.billedKWh,
			SellerName:       seller,
			DeliveryLocation: s.location,
			LineNote:         strings.Join(s.notes, " + "),
		})
	}

	return out, nil
}

type parsedPeriod struct {
	start core.ReceiptTime
	end   core.Value[core.ReceiptTime]
}

func sniffXMLRoot(data []byte) (local, space string, err error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", "", fmt.Errorf("read XML token: %w", err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			return se.Name.Local, se.Name.Space, nil
		}
	}
}

func verifyTrailingXML(dec *xml.Decoder) error {
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("trailing XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			if len(bytes.TrimSpace(t)) > 0 {
				return errors.New("unexpected trailing character data")
			}
		case xml.Comment, xml.ProcInst:
			// Valid trailing comments or processing instructions.
		default:
			return errors.New("unexpected trailing XML element")
		}
	}
}

func resolveHeaderPeriod(doc ciiInvoice) (parsedPeriod, bool, error) {
	if doc.Transaction.Settlement.BillingPeriod != nil {
		p, ok, err := parseCIIPeriod(doc.Transaction.Settlement.BillingPeriod)
		if ok || err != nil {
			return p, ok, err
		}
	}
	if doc.Transaction.Delivery.ActualDelivery != nil &&
		doc.Transaction.Delivery.ActualDelivery.OccurrenceDateTime != nil &&
		doc.Transaction.Delivery.ActualDelivery.OccurrenceDateTime.DateTimeString != nil {
		dt := doc.Transaction.Delivery.ActualDelivery.OccurrenceDateTime.DateTimeString
		if strings.TrimSpace(dt.Value) != "" {
			t, err := parseCIIDateTime(*dt)
			if err != nil {
				return parsedPeriod{}, false, err
			}
			return parsedPeriod{start: t}, true, nil
		}
	}
	if doc.ExchangedDocument.IssueDateTime.DateTimeString != nil {
		dt := doc.ExchangedDocument.IssueDateTime.DateTimeString
		if strings.TrimSpace(dt.Value) != "" {
			t, err := parseCIIDateTime(*dt)
			if err != nil {
				return parsedPeriod{}, false, err
			}
			return parsedPeriod{start: t}, true, nil
		}
	}
	return parsedPeriod{}, false, nil
}

func resolveLinePeriod(
	item ciiLineItem,
	headerPeriod parsedPeriod,
	headerPeriodOK bool,
	headerPeriodErr error,
) (parsedPeriod, bool, error) {
	if item.Settlement.BillingPeriod != nil {
		p, ok, err := parseCIIPeriod(item.Settlement.BillingPeriod)
		if err != nil {
			return parsedPeriod{}, false, err
		}
		if ok {
			return p, true, nil
		}
	}
	if item.Delivery.ActualDelivery != nil &&
		item.Delivery.ActualDelivery.OccurrenceDateTime != nil &&
		item.Delivery.ActualDelivery.OccurrenceDateTime.DateTimeString != nil {
		dt := item.Delivery.ActualDelivery.OccurrenceDateTime.DateTimeString
		if strings.TrimSpace(dt.Value) != "" {
			t, err := parseCIIDateTime(*dt)
			if err != nil {
				return parsedPeriod{}, false, err
			}
			// Keep the delivery date for matching, but do not treat it as an explicit
			// billing period eligible for merging split lines.
			return parsedPeriod{start: t}, false, nil
		}
	}
	if headerPeriodOK {
		return headerPeriod, false, nil
	}
	if headerPeriodErr != nil {
		return parsedPeriod{}, false, headerPeriodErr
	}
	return parsedPeriod{}, false, errors.New("line has no billing period, delivery date, or invoice date")
}

func parseCIIPeriod(p *ciiPeriod) (parsedPeriod, bool, error) {
	var hasStart, hasEnd bool
	var start, end core.ReceiptTime
	if p.StartDateTime != nil && p.StartDateTime.DateTimeString != nil && strings.TrimSpace(p.StartDateTime.DateTimeString.Value) != "" {
		t, err := parseCIIDateTime(*p.StartDateTime.DateTimeString)
		if err != nil {
			return parsedPeriod{}, false, fmt.Errorf("StartDateTime: %w", err)
		}
		start = t
		hasStart = true
	}
	if p.EndDateTime != nil && p.EndDateTime.DateTimeString != nil && strings.TrimSpace(p.EndDateTime.DateTimeString.Value) != "" {
		t, err := parseCIIDateTime(*p.EndDateTime.DateTimeString)
		if err != nil {
			return parsedPeriod{}, false, fmt.Errorf("EndDateTime: %w", err)
		}
		end = t
		hasEnd = true
	}
	if !hasStart && !hasEnd {
		return parsedPeriod{}, false, nil
	}
	if !hasStart {
		return parsedPeriod{start: end}, true, nil
	}
	if !hasEnd {
		return parsedPeriod{start: start}, true, nil
	}
	if endBeforeStart(start, end) {
		return parsedPeriod{}, false, errors.New("EndDateTime is before StartDateTime")
	}
	return parsedPeriod{start: start, end: core.Value[core.ReceiptTime]{V: end, OK: true}}, true, nil
}

// parseCIIDateTime parses an EN 16931 / UNECE 2379 DateTimeString:
//   - format="102" (YYYYMMDD) and YYYY-MM-DD -> DateOnly
//   - format="205" (YYYYMMDDHHMM[SS]±HHMM / Z) and RFC 3339 -> exact UTC instant
//   - format="203" (YYYYMMDDHHMM) and format="204" (YYYYMMDDHHMMSS), which carry no time
//     zone -> validated, then returned as DateOnly so matching interprets the calendar day
//     in the driver's time zone rather than guessing UTC.
func parseCIIDateTime(dt ciiDateTime) (core.ReceiptTime, error) {
	val := strings.TrimSpace(dt.Value)
	format := strings.TrimSpace(dt.Format)
	if val == "" {
		return core.ReceiptTime{}, errors.New("empty date")
	}

	switch format {
	case "102":
		if len(val) != 8 || !allDigits(val) {
			return core.ReceiptTime{}, errors.New("expected YYYYMMDD for format 102")
		}
		t, err := time.Parse("20060102", val)
		if err != nil {
			return core.ReceiptTime{}, errors.New("invalid YYYYMMDD date")
		}
		return core.ReceiptTime{Time: t.UTC(), DateOnly: true}, nil

	case "203":
		if len(val) != 12 || !allDigits(val) {
			return core.ReceiptTime{}, errors.New("expected YYYYMMDDHHMM for format 203")
		}
		t, err := time.Parse("200601021504", val)
		if err != nil {
			return core.ReceiptTime{}, errors.New("invalid YYYYMMDDHHMM timestamp")
		}
		y, m, d := t.Date()
		return core.ReceiptTime{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), DateOnly: true}, nil

	case "204":
		if len(val) != 14 || !allDigits(val) {
			return core.ReceiptTime{}, errors.New("expected YYYYMMDDHHMMSS for format 204")
		}
		t, err := time.Parse("20060102150405", val)
		if err != nil {
			return core.ReceiptTime{}, errors.New("invalid YYYYMMDDHHMMSS timestamp")
		}
		y, m, d := t.Date()
		return core.ReceiptTime{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), DateOnly: true}, nil

	case "205":
		if t, ok := parseCompactOffsetTime(val); ok {
			return core.ReceiptTime{Time: t.UTC()}, nil
		}
		if t, err := time.Parse(time.RFC3339Nano, val); err == nil {
			return core.ReceiptTime{Time: t.UTC()}, nil
		}
		return core.ReceiptTime{}, errors.New("expected YYYYMMDDHHMM±HHMM or RFC 3339 for format 205")

	default:
		if len(val) == 8 && allDigits(val) {
			t, err := time.Parse("20060102", val)
			if err != nil {
				return core.ReceiptTime{}, errors.New("invalid YYYYMMDD date")
			}
			return core.ReceiptTime{Time: t.UTC(), DateOnly: true}, nil
		}
		if t, ok := parseCompactOffsetTime(val); ok {
			return core.ReceiptTime{Time: t.UTC()}, nil
		}
		return parseReceiptTime(val)
	}
}

func parseCompactOffsetTime(val string) (time.Time, bool) {
	for _, layout := range []string{
		"200601021504Z0700",
		"200601021504Z07:00",
		"20060102150405Z0700",
		"20060102150405Z07:00",
	} {
		if t, err := time.Parse(layout, val); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// parseExactDecimal parses a non-negative plain decimal string (optional leading '+',
// ASCII digits with optional '.' fractional part, no comma, no exponent) into an exact *big.Rat.
func parseExactDecimal(raw string) (*big.Rat, error) {
	if strings.Contains(raw, ",") {
		return nil, errors.New("must use '.' as decimal separator")
	}
	raw = strings.TrimPrefix(raw, "+")
	intPart, fracPart, hasDot := strings.Cut(raw, ".")
	if intPart == "" || !allDigits(intPart) || (hasDot && (fracPart == "" || !allDigits(fracPart))) {
		return nil, errors.New("must be a non-negative decimal number")
	}
	// Guard against absurdly huge decimal strings before big.Rat allocation.
	if len(intPart) > 20 || len(fracPart) > 20 {
		return nil, errors.New("decimal precision out of range")
	}
	r, ok := new(big.Rat).SetString(raw)
	if !ok {
		return nil, errors.New("invalid decimal number")
	}
	return r, nil
}

// resolveHeaderVATFallback returns the VAT rate a line without its own ApplicableTradeTax
// takes: the header's rate when every header tax entry agrees on it (treating an exempt
// entry without RateApplicablePercent as 0 %, unless CategoryCode is S). No header tax,
// an S-category entry without a rate, or several different rates (including mixed taxed
// and exempt) give no fallback: the line's rate is unknown.
func resolveHeaderVATFallback(taxes []ciiTradeTax) (*big.Rat, bool) {
	if len(taxes) == 0 {
		return nil, false
	}
	var single *big.Rat
	for _, tx := range taxes {
		raw := strings.TrimSpace(tx.RateApplicablePercent)
		var r *big.Rat
		if raw == "" {
			if strings.EqualFold(strings.TrimSpace(tx.CategoryCode), "S") {
				return nil, false
			}
			r = new(big.Rat)
		} else {
			var err error
			r, err = parseExactDecimal(raw)
			if err != nil || r.Cmp(big.NewRat(100, 1)) > 0 {
				return nil, false
			}
		}
		if single == nil {
			single = r
		} else if single.Cmp(r) != 0 {
			return nil, false
		}
	}
	return single, single != nil
}

func resolveLineVAT(taxes []ciiTradeTax, headerFallback *big.Rat, hasHeaderFallback bool) (*big.Rat, error) {
	if len(taxes) == 0 {
		if hasHeaderFallback {
			return headerFallback, nil
		}
		// Guessing 0 % here would understate the gross amount.
		return nil, errors.New("missing (no ApplicableTradeTax on the line and no single VAT rate on the invoice)")
	}
	hasStandardWithoutRate := false
	for _, tx := range taxes {
		raw := strings.TrimSpace(tx.RateApplicablePercent)
		if raw == "" {
			if strings.EqualFold(strings.TrimSpace(tx.CategoryCode), "S") {
				hasStandardWithoutRate = true
			}
			continue
		}
		r, err := parseExactDecimal(raw)
		if err != nil {
			return nil, err
		}
		if r.Cmp(big.NewRat(100, 1)) > 0 {
			return nil, errors.New("must be <= 100")
		}
		return r, nil
	}
	if hasStandardWithoutRate {
		if hasHeaderFallback {
			return headerFallback, nil
		}
		return nil, errors.New("missing for standard-rated category S")
	}
	// Tax element present without rate (e.g. exempt category E/Z/AE/K/G/O): 0 % VAT.
	return new(big.Rat), nil
}

// applyVAT computes exact net * (1 + vatPercent / 100).
func applyVAT(net, vatPercent *big.Rat) *big.Rat {
	if vatPercent == nil || vatPercent.Sign() == 0 {
		return new(big.Rat).Set(net)
	}
	hundred := big.NewRat(100, 1)
	factor := new(big.Rat).Quo(vatPercent, hundred)
	factor.Add(factor, big.NewRat(1, 1))
	return new(big.Rat).Mul(net, factor)
}

// ratToAmount rounds a non-negative *big.Rat half-up to exact minor units for
// currencyCode, returning both minor units and the matching major-unit float64.
func ratToAmount(r *big.Rat, currencyCode string) (minor int64, major float64, err error) {
	if r == nil || r.Sign() < 0 {
		return 0, 0, errors.New("must be non-negative")
	}
	digits := 2
	if cur, ok := core.CurrencyOf(currencyCode); ok {
		digits = cur.MinorDigits
	}
	scale := int64(1)
	for range digits {
		scale *= 10
	}

	scaled := new(big.Rat).Mul(r, big.NewRat(scale, 1))
	num := new(big.Int).Set(scaled.Num())
	den := scaled.Denom()
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	// Half-up rounding: if 2*rem >= den, round up.
	twiceRem := new(big.Int).Lsh(rem, 1)
	if twiceRem.Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() || q.Int64() > MaxAmountMinor {
		return 0, 0, errors.New("exceeds maximum amount")
	}
	minor = q.Int64()
	major, err = strconv.ParseFloat(formatMinorDecimal(minor, digits), 64)
	if err != nil {
		return 0, 0, fmt.Errorf("format major amount: %w", err)
	}
	return minor, major, nil
}

func formatMinorDecimal(minor int64, digits int) string {
	if digits <= 0 {
		return strconv.FormatInt(minor, 10)
	}
	scale := int64(1)
	for range digits {
		scale *= 10
	}
	return fmt.Sprintf("%d.%0*d", minor/scale, digits, minor%scale)
}

func parseLineEnergy(q *ciiQuantity) (core.Value[float64], error) {
	if q == nil {
		return core.Value[float64]{}, nil
	}
	unit := strings.ToUpper(strings.TrimSpace(q.UnitCode))
	if unit != "KWH" && unit != "WHR" {
		return core.Value[float64]{}, nil
	}
	raw := strings.TrimSpace(q.Value)
	if raw == "" {
		return core.Value[float64]{}, nil
	}
	if strings.Contains(raw, ",") {
		return core.Value[float64]{}, errors.New("BilledQuantity must use '.' as decimal separator")
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return core.Value[float64]{}, errors.New("BilledQuantity must be a finite number")
	}
	if unit == "WHR" {
		v /= 1000
	}
	if v <= 0 || v > MaxEnergyKWh {
		return core.Value[float64]{}, fmt.Errorf("BilledQuantity must be > 0 and <= %d kWh", MaxEnergyKWh)
	}
	return core.Value[float64]{V: v, OK: true}, nil
}

func formatTradePartyLocation(p *ciiTradeParty) string {
	if p == nil {
		return ""
	}
	var parts []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		for _, existing := range parts {
			if strings.EqualFold(existing, s) {
				return
			}
		}
		parts = append(parts, s)
	}
	add(p.Name)
	if p.Address != nil {
		add(p.Address.LineOne)
		add(p.Address.CityName)
	}
	return strings.Join(parts, ", ")
}

func joinNotes(notes []ciiNote) string {
	var parts []string
	seen := make(map[string]struct{}, len(notes))
	for _, n := range notes {
		s := strings.TrimSpace(n.Content)
		if s != "" {
			parts = appendUniqueNote(parts, seen, s)
		}
	}
	return strings.Join(parts, " — ")
}

func combineLineNote(productName string, notes []ciiNote) string {
	var parts []string
	seen := make(map[string]struct{}, len(notes)+1)
	if name := strings.TrimSpace(productName); name != "" {
		parts = appendUniqueNote(parts, seen, name)
	}
	for _, n := range notes {
		s := strings.TrimSpace(n.Content)
		if s == "" {
			continue
		}
		parts = appendUniqueNote(parts, seen, s)
	}
	return strings.Join(parts, " — ")
}

func appendUniqueNote(parts []string, seen map[string]struct{}, s string) []string {
	key := strings.ToLower(s)
	if _, dup := seen[key]; dup {
		return parts
	}
	seen[key] = struct{}{}
	return append(parts, s)
}

func samePeriod(aStart core.ReceiptTime, aEnd core.Value[core.ReceiptTime], bStart core.ReceiptTime, bEnd core.Value[core.ReceiptTime]) bool {
	if aStart.DateOnly != bStart.DateOnly || !aStart.Time.Equal(bStart.Time) {
		return false
	}
	if aEnd.OK != bEnd.OK {
		return false
	}
	if !aEnd.OK {
		return true
	}
	return aEnd.V.DateOnly == bEnd.V.DateOnly && aEnd.V.Time.Equal(bEnd.V.Time)
}

func sameLocation(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return true
	}
	return strings.EqualFold(a, b)
}
