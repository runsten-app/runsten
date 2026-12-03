package receipt

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"runsten/internal/core"
)

// TestReadRealWorldFixtures verifies Read against unmodified third-party Factur-X /
// ZUGFeRD 2.2 EN 16931 sample files (Apache-2.0, from ZUGFeRD/b2b) in both PDF/A-3
// and standalone CII XML form, and checks that both forms produce identical lines
// and deduplication fingerprints.
func TestReadRealWorldFixtures(t *testing.T) {
	readFixture := func(name string) Result {
		t.Helper()
		f, err := os.Open(filepath.Join("testdata", name)) //nolint:gosec // repository test fixture
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		defer func() { _ = f.Close() }()
		res, err := Read(name, f)
		if err != nil {
			t.Fatalf("Read(%s) error: %v", name, err)
		}
		if len(res.Errors) != 0 {
			t.Fatalf("Read(%s) row errors: %+v", name, res.Errors)
		}
		return res
	}

	pdfRes := readFixture("EN16931_Einfach.pdf")
	xmlRes := readFixture("EN16931_Einfach.cii.xml")

	wantDate := time.Date(2018, 3, 5, 0, 0, 0, 0, time.UTC)
	check := func(name string, res Result) {
		t.Helper()
		if len(res.Lines) != 2 {
			t.Fatalf("%s: len(Lines) = %d, want 2: %+v", name, len(res.Lines), res.Lines)
		}
		// Line 1: 198.00 EUR net + 19 % VAT = 235.62 EUR
		l1 := res.Lines[0]
		if l1.Row != 1 || l1.GrossMinor != 23562 || l1.Currency != "EUR" ||
			!l1.Start.DateOnly || !l1.Start.Time.Equal(wantDate) ||
			l1.BilledKWh.OK || l1.SellerName != "Lieferant GmbH" ||
			l1.LineNote != "Trennblätter A4" {
			t.Errorf("%s line 1 = %+v", name, l1)
		}
		// Line 2: 275.00 EUR net + 7 % VAT = 294.25 EUR
		l2 := res.Lines[1]
		if l2.Row != 2 || l2.GrossMinor != 29425 || l2.Currency != "EUR" ||
			!l2.Start.DateOnly || !l2.Start.Time.Equal(wantDate) ||
			l2.BilledKWh.OK || l2.SellerName != "Lieferant GmbH" ||
			l2.LineNote != "Joghurt Banane" {
			t.Errorf("%s line 2 = %+v", name, l2)
		}
	}

	check("EN16931_Einfach.pdf", pdfRes)
	check("EN16931_Einfach.cii.xml", xmlRes)

	for i := range pdfRes.Lines {
		fpPDF := core.ReceiptFingerprint(pdfRes.Lines[i])
		fpXML := core.ReceiptFingerprint(xmlRes.Lines[i])
		if fpPDF != fpXML {
			t.Errorf("line %d fingerprint mismatch: pdf=%s xml=%s", i+1, fpPDF, fpXML)
		}
	}
}
