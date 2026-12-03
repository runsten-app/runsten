package receipt

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestReadCSVValid(t *testing.T) {
	// Includes UTF-8 BOM, reordered & mixed-case headers, unknown column, blank row,
	// timezone offset, date-only, 0-digit currency (ISK), fractional rounding, and free charge.
	input := "\xEF\xBB\xBF" + strings.Join([]string{
		"Currency_Code, Billing_Period_Start, Billing_Period_End, Gross_Amount, Billed_Quantity_kWh, Seller_Name, Delivery_Location, Line_Note, Extra_Col",
		"eur,2026-09-28T18:30:00+02:00,2026-09-28T19:15:00+02:00,18.42,31.45,EnBW mobility+,Am Mantel 1 Bruchsal,DC fast charge,ignored",
		"",
		"EUR,2026-09-29,,0,,City Charger,,Free charging,",
		"ISK,2026-09-30,2026-09-30,2500.6,22.5,ON Power,Reykjavik,,",
		"EUR,2026-09-28T10:00:00Z,,12.345,15,IONITY,,,",
	}, "\r\n")

	res, err := ReadCSV("statement.csv", strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("unexpected row errors: %+v", res.Errors)
	}
	if len(res.Lines) != 4 {
		t.Fatalf("len(Lines) = %d, want 4", len(res.Lines))
	}

	l0 := res.Lines[0]
	if l0.File != "statement.csv" || l0.Row != 2 ||
		l0.Start.DateOnly || !l0.Start.Time.Equal(time.Date(2026, 9, 28, 16, 30, 0, 0, time.UTC)) ||
		!l0.End.OK || !l0.End.V.Time.Equal(time.Date(2026, 9, 28, 17, 15, 0, 0, time.UTC)) ||
		l0.GrossMinor != 1842 || l0.Currency != "EUR" || !l0.BilledKWh.OK || l0.BilledKWh.V != 31.45 ||
		l0.SellerName != "EnBW mobility+" || l0.DeliveryLocation != "Am Mantel 1 Bruchsal" || l0.LineNote != "DC fast charge" {
		t.Errorf("line 0 = %+v", l0)
	}

	l1 := res.Lines[1]
	if l1.Row != 4 || !l1.Start.DateOnly || l1.End.OK || l1.GrossMinor != 0 || l1.BilledKWh.OK {
		t.Errorf("line 1 (date-only free) = %+v", l1)
	}

	l2 := res.Lines[2]
	if l2.Currency != "ISK" || l2.GrossMinor != 2501 || !l2.End.OK || !l2.End.V.DateOnly {
		t.Errorf("line 2 (ISK 0-digit rounding) = %+v", l2)
	}

	l3 := res.Lines[3]
	if l3.GrossMinor != 1235 {
		t.Errorf("line 3 (half-up rounding 12.345 -> 1235) = %d", l3.GrossMinor)
	}
}

func TestReadCSVFormatErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"empty", "", "file is empty"},
		{"missing required", "billing_period_start,gross_amount\n2026-09-28,10.00\n", "missing required column(s): currency_code"},
		{"duplicate header", "billing_period_start,gross_amount,currency_code,gross_amount\n2026-09-28,10.00,EUR,10\n", "duplicate column"},
		{"no data rows", "billing_period_start,gross_amount,currency_code\n\n   \n", "no data rows"},
		{"invalid utf8 header", "billing_period_start,\xff,currency_code\n", "not valid UTF-8"},
		{"nul in header", "billing_period_start,gross_amount\x00,currency_code\n", "NUL"},
		{"broken quote", "billing_period_start,gross_amount,currency_code\n\"unterminated,10.00,EUR\n", "row 2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadCSV("bad.csv", strings.NewReader(tc.body))
			var fe *FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("err = %v, want *FormatError", err)
			}
			if !strings.Contains(fe.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", fe.Error(), tc.want)
			}
		})
	}

	t.Run("too many rows", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("billing_period_start,gross_amount,currency_code\n")
		for range MaxRows + 1 {
			b.WriteString("2026-09-28,10.00,EUR\n")
		}
		_, err := ReadCSV("huge.csv", strings.NewReader(b.String()))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "more than") {
			t.Fatalf("err = %v, want too-many-rows FormatError", err)
		}
	})

	t.Run("exceeds max bytes mid-quote", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("billing_period_start,gross_amount,currency_code,line_note\n")
		b.WriteString("2026-09-28,10.00,EUR,\"")
		b.WriteString(strings.Repeat("x", MaxCSVBytes+100))
		b.WriteString("\"\n")
		_, err := ReadCSV("oversized.csv", strings.NewReader(b.String()))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "exceeds") {
			t.Fatalf("err = %v, want size-limit FormatError", err)
		}
	})
}

func TestReadCSVRowErrors(t *testing.T) {
	body := strings.Join([]string{
		"billing_period_start,billing_period_end,gross_amount,currency_code,billed_quantity_kwh,line_note",
		"2026-09-28 18:30:00,,10.00,EUR,20,",                 // naive timestamp (missing tz)
		"2026-09-28T18:30:00Z,2026-09-28T18:00:00Z,10,EUR,,", // end before start
		"2026-09-28,,\"10,50\",EUR,20,",                      // comma decimal
		"2026-09-28,,-5.00,EUR,20,",                          // negative amount
		"2026-09-28,,10.00,EURO,20,",                         // bad currency
		"2026-09-28,,10.00,EUR,0,",                           // kWh <= 0
		"2026-09-28,,10.00,EUR,501,",                         // kWh > 500
		"2026-09-28,,10.00,EUR,\"20,5\",",                    // kWh comma decimal
		"2026-09-28,,99999999999,EUR,20,",                    // exceeds max amount
		"2026-09-28,,10.00,EUR",                              // wrong column count
		"2026-09-28,,10.00,EUR,20,bad\x00note",               // NUL character rejected
		"2026-09-28,,15.00,EUR,25,ok",                        // valid row!
	}, "\n")

	res, err := ReadCSV("mixed.csv", strings.NewReader(body))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Lines) != 1 || res.Lines[0].Row != 13 {
		t.Errorf("valid lines = %+v, want 1 line at row 13", res.Lines)
	}
	if len(res.Errors) != 11 {
		t.Errorf("len(Errors) = %d, want 11: %+v", len(res.Errors), res.Errors)
	}
	if last := res.Errors[len(res.Errors)-1]; last.Row != 12 || !strings.Contains(last.Message, "NUL") {
		t.Errorf("NUL row error = %+v, want row 12 mentioning NUL", last)
	}
}
