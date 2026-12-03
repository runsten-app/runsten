package receipt

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestReadDispatch(t *testing.T) {
	csvBody := "billing_period_start,gross_amount,currency_code\n2026-09-28,12.50,EUR\n"
	pdfBody := buildFacturXPDF(t, []byte(sampleFacturXSingle), true, false, true, false)

	tests := []struct {
		name      string
		file      string
		body      []byte
		wantMinor int64
	}{
		{"csv by content", "statement.csv", []byte(csvBody), 1250},
		{"csv mentioning %PDF- in note", "statement.csv", []byte("billing_period_start,gross_amount,currency_code,line_note\n2026-09-28,12.50,EUR,Converted from %PDF-1.7\n"), 1250},
		{"csv with leading <source> column", "statement.csv", []byte("<source>,billing_period_start,gross_amount,currency_code\napp,2026-09-28,12.50,EUR\n"), 1250},
		{"xml by content", "factur-x.xml", []byte(sampleFacturXSingle), 1842},
		{"xml without extension and BOM", "invoice", append([]byte{0xEF, 0xBB, 0xBF}, []byte(sampleFacturXSingle)...), 1842},
		{"pdf by magic", "invoice.pdf", pdfBody, 1842},
		{"pdf without extension", "download", pdfBody, 1842},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Read(tc.file, bytes.NewReader(tc.body))
			if err != nil {
				t.Fatalf("Read(%q) error: %v", tc.file, err)
			}
			if len(res.Lines) != 1 || res.Lines[0].GrossMinor != tc.wantMinor {
				t.Fatalf("Read(%q) = %+v, want GrossMinor=%d", tc.file, res.Lines, tc.wantMinor)
			}
		})
	}

	t.Run("malformed .pdf uses PDF error", func(t *testing.T) {
		_, err := Read("broken.pdf", strings.NewReader("not really a pdf"))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "not a PDF") {
			t.Fatalf("err = %v, want PDF FormatError", err)
		}
	})

	t.Run("malformed .xml uses XML error", func(t *testing.T) {
		_, err := Read("broken.xml", strings.NewReader("not really xml"))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "malformed XML") {
			t.Fatalf("err = %v, want XML FormatError", err)
		}
	})

	t.Run("empty file", func(t *testing.T) {
		_, err := Read("empty.pdf", strings.NewReader(""))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "empty") {
			t.Fatalf("err = %v, want empty FormatError", err)
		}
	})
}
