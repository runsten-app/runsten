// Package receipt reads charging receipts and monthly provider statements into
// core.ReceiptLine values for matching against derived charges. It holds the parsers of
// the formats Runsten reads natively (Runsten's documented EN 16931 CSV, and Factur-X /
// ZUGFeRD EN 16931 CII XML either standalone or embedded in a PDF/A-3 file), and knows
// neither HTTP nor the database.
package receipt

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"runsten/internal/core"
)

// Limits of a receipt file.
const (
	MaxRows        = 2000
	MaxAmountMinor = 1_000_000_000
	MaxEnergyKWh   = 500
	MaxCSVBytes    = 4 << 20
	MaxXMLBytes    = 4 << 20
	MaxPDFBytes    = 16 << 20
)

// CSV column names, aligned on EN 16931 business terms.
const (
	ColStart    = "billing_period_start"
	ColEnd      = "billing_period_end"
	ColAmount   = "gross_amount"
	ColCurrency = "currency_code"
	ColEnergy   = "billed_quantity_kwh"
	ColSeller   = "seller_name"
	ColLocation = "delivery_location"
	ColNote     = "line_note"
)

var requiredColumns = []string{ColStart, ColAmount, ColCurrency}

// FormatError reports that an uploaded file is not a valid Runsten receipt (bad syntax,
// unsupported PDF/XML structure, missing required fields, empty file, or size/row limits
// exceeded).
type FormatError struct{ Reason string }

func (e *FormatError) Error() string { return "invalid receipt: " + e.Reason }

// RowError reports a single row or invoice line in an otherwise valid receipt whose
// values could not be read.
type RowError struct {
	File    string
	Row     int // 1-based row/line index in the source (CSV header is row 1; XML lines start at 1)
	Message string
}

// Result is what a receipt parser read from a receipt file.
type Result struct {
	Lines  []core.ReceiptLine
	Errors []RowError
}

// ReadCSV reads a Runsten receipt CSV file (RFC 4180, UTF-8 with optional BOM, comma
// delimited, decimal point '.'). Columns are matched by header name without regard to
// case or surrounding whitespace; unknown columns are ignored and completely blank rows
// are skipped.
func ReadCSV(file string, r io.Reader) (Result, error) {
	lr := &io.LimitedReader{R: r, N: MaxCSVBytes + 1}
	br := bufio.NewReader(lr)
	// Strip an optional UTF-8 BOM, which spreadsheets often prepend.
	if bom, err := br.Peek(3); err == nil && bom[0] == 0xEF && bom[1] == 0xBB && bom[2] == 0xBF {
		_, _ = br.Discard(3)
	}

	cr := csv.NewReader(br)
	cr.FieldsPerRecord = -1 // checked per row after skipping blank lines

	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return Result{}, &FormatError{Reason: prefix(file, "file is empty")}
	}
	if err != nil {
		if lr.N == 0 {
			return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("CSV exceeds %d MiB", MaxCSVBytes>>20))}
		}
		return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("header row: %v", err))}
	}
	cols := make(map[string]int, len(header))
	for i, h := range header {
		if !utf8.ValidString(h) {
			return Result{}, &FormatError{Reason: prefix(file, "header is not valid UTF-8")}
		}
		if strings.ContainsRune(h, 0) {
			return Result{}, &FormatError{Reason: prefix(file, "header contains NUL character")}
		}
		name := strings.ToLower(strings.TrimSpace(h))
		if name == "" {
			continue
		}
		if _, dup := cols[name]; dup {
			return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("duplicate column %q", name))}
		}
		cols[name] = i
	}
	var missing []string
	for _, req := range requiredColumns {
		if _, ok := cols[req]; !ok {
			missing = append(missing, req)
		}
	}
	if len(missing) > 0 {
		return Result{}, &FormatError{Reason: prefix(file, "missing required column(s): "+strings.Join(missing, ", "))}
	}

	var out Result
	dataRows := 0
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if lr.N == 0 {
				return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("CSV exceeds %d MiB", MaxCSVBytes>>20))}
			}
			var pe *csv.ParseError
			if errors.As(err, &pe) && pe.Line > 0 {
				return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("row %d: %v", pe.Line, err))}
			}
			return Result{}, &FormatError{Reason: prefix(file, err.Error())}
		}
		if isBlankRow(rec) {
			continue
		}
		rowNum, _ := cr.FieldPos(0)
		dataRows++
		if dataRows > MaxRows {
			return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("more than %d rows", MaxRows))}
		}
		if msg := checkRowText(rec); msg != "" {
			out.Errors = append(out.Errors, RowError{File: file, Row: rowNum, Message: msg})
			continue
		}
		if len(rec) != len(header) {
			out.Errors = append(out.Errors, RowError{
				File:    file,
				Row:     rowNum,
				Message: fmt.Sprintf("expected %d columns, got %d", len(header), len(rec)),
			})
			continue
		}
		line, msg := parseRow(file, rowNum, cols, rec)
		if msg != "" {
			out.Errors = append(out.Errors, RowError{File: file, Row: rowNum, Message: msg})
			continue
		}
		out.Lines = append(out.Lines, line)
	}
	if lr.N == 0 {
		return Result{}, &FormatError{Reason: prefix(file, fmt.Sprintf("CSV exceeds %d MiB", MaxCSVBytes>>20))}
	}
	if dataRows == 0 {
		return Result{}, &FormatError{Reason: prefix(file, "no data rows")}
	}
	return out, nil
}

func prefix(file, msg string) string {
	if file == "" {
		return msg
	}
	return file + ": " + msg
}

func isBlankRow(rec []string) bool {
	for _, cell := range rec {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

func checkRowText(rec []string) string {
	for _, cell := range rec {
		if !utf8.ValidString(cell) {
			return "row is not valid UTF-8"
		}
		if strings.ContainsRune(cell, 0) {
			return "row contains NUL character"
		}
	}
	return ""
}

func parseRow(file string, rowNum int, cols map[string]int, rec []string) (core.ReceiptLine, string) {
	cell := func(name string) string {
		i, ok := cols[name]
		if !ok || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}

	startRaw := cell(ColStart)
	if startRaw == "" {
		return core.ReceiptLine{}, ColStart + " is required"
	}
	start, err := parseReceiptTime(startRaw)
	if err != nil {
		return core.ReceiptLine{}, ColStart + ": " + err.Error()
	}

	var end core.Value[core.ReceiptTime]
	if endRaw := cell(ColEnd); endRaw != "" {
		et, err := parseReceiptTime(endRaw)
		if err != nil {
			return core.ReceiptLine{}, ColEnd + ": " + err.Error()
		}
		if endBeforeStart(start, et) {
			return core.ReceiptLine{}, ColEnd + " is before " + ColStart
		}
		end = core.Value[core.ReceiptTime]{V: et, OK: true}
	}

	curRaw := strings.ToUpper(cell(ColCurrency))
	if !isISO4217(curRaw) {
		return core.ReceiptLine{}, ColCurrency + " must be a 3-letter ISO 4217 code (e.g. EUR)"
	}

	amountRaw := cell(ColAmount)
	if amountRaw == "" {
		return core.ReceiptLine{}, ColAmount + " is required"
	}
	minor, major, err := parseAmount(amountRaw, curRaw)
	if err != nil {
		return core.ReceiptLine{}, ColAmount + ": " + err.Error()
	}

	var billedKWh core.Value[float64]
	if kwhRaw := cell(ColEnergy); kwhRaw != "" {
		if strings.Contains(kwhRaw, ",") {
			return core.ReceiptLine{}, ColEnergy + " must use '.' as decimal separator"
		}
		v, err := strconv.ParseFloat(kwhRaw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > MaxEnergyKWh {
			return core.ReceiptLine{}, fmt.Sprintf("%s must be a number > 0 and <= %d", ColEnergy, MaxEnergyKWh)
		}
		billedKWh = core.Value[float64]{V: v, OK: true}
	}

	return core.ReceiptLine{
		File:             file,
		Row:              rowNum,
		Start:            start,
		End:              end,
		GrossMinor:       minor,
		GrossMajor:       major,
		Currency:         curRaw,
		BilledKWh:        billedKWh,
		SellerName:       cell(ColSeller),
		DeliveryLocation: cell(ColLocation),
		LineNote:         cell(ColNote),
	}, ""
}

func parseReceiptTime(raw string) (core.ReceiptTime, error) {
	if len(raw) == len(time.DateOnly) {
		t, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			return core.ReceiptTime{}, errors.New("expected RFC 3339 with time zone or YYYY-MM-DD")
		}
		return core.ReceiptTime{Time: t.UTC(), DateOnly: true}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return core.ReceiptTime{}, errors.New("expected RFC 3339 with time zone or YYYY-MM-DD")
	}
	return core.ReceiptTime{Time: t.UTC()}, nil
}

func endBeforeStart(start, end core.ReceiptTime) bool {
	switch {
	case !start.DateOnly && !end.DateOnly:
		return end.Time.Before(start.Time)
	case start.DateOnly && end.DateOnly:
		return end.Time.Before(start.Time)
	case start.DateOnly && !end.DateOnly:
		// Furthest positive UTC offset is UTC+14.
		return end.Time.Before(start.Time.Add(-14 * time.Hour))
	default:
		// Timestamped start, date-only end: allow up to UTC-12 end of day.
		return end.Time.Add(36 * time.Hour).Before(start.Time)
	}
}

func isISO4217(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := range 3 {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

// parseAmount parses a non-negative decimal amount in major units into exact minor units
// for currencyCode (using the currency's ISO 4217 minor digits when accepted, else 2),
// rounding half-up when extra fractional digits are given.
func parseAmount(raw, currencyCode string) (minor int64, major float64, err error) {
	if strings.Contains(raw, ",") {
		return 0, 0, errors.New("must use '.' as decimal separator")
	}
	intPart, fracPart, hasDot := strings.Cut(raw, ".")
	if intPart == "" || !allDigits(intPart) || (hasDot && (fracPart == "" || !allDigits(fracPart))) {
		return 0, 0, errors.New("must be a non-negative decimal number (e.g. 18.42)")
	}
	major, err = strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(major) || math.IsInf(major, 0) {
		return 0, 0, errors.New("must be a finite decimal number")
	}

	digits := 2
	if cur, ok := core.CurrencyOf(currencyCode); ok {
		digits = cur.MinorDigits
	}
	scale := int64(1)
	for range digits {
		scale *= 10
	}

	intVal, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil || intVal > MaxAmountMinor/scale {
		return 0, 0, fmt.Errorf("exceeds maximum amount")
	}
	minor = intVal * scale

	var fracVal int64
	roundUp := false
	for i := 0; i < digits; i++ {
		fracVal *= 10
		if i < len(fracPart) {
			fracVal += int64(fracPart[i] - '0')
		}
	}
	if len(fracPart) > digits && fracPart[digits] >= '5' {
		roundUp = true
	}
	minor += fracVal
	if roundUp {
		minor++
	}
	if minor > MaxAmountMinor {
		return 0, 0, fmt.Errorf("exceeds maximum amount")
	}
	return minor, major, nil
}

func allDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
