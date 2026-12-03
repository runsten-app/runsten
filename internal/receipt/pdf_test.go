package receipt

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func zlibCompress(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// buildFacturXPDF constructs a minimal synthetic PDF/A-3 document containing optional
// XMP metadata, a page stream, an embedded Factur-X/ZUGFeRD XML stream (compressed or
// plain, direct or indirect /Length), and an optional /Filespec entry.
func buildFacturXPDF(t *testing.T, xmlBody []byte, compress, indirectLen, includeFilespec, utf16UF bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")

	// Object 1: Catalog
	buf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	// Object 2: XMP metadata stream (must be skipped)
	xmp := `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF/></x:xmpmeta>`
	fmt.Fprintf(&buf, "2 0 obj\n<< /Type /Metadata /Subtype /XML /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(xmp), xmp)
	// Object 3: Page content stream mentioning "/Encrypt" in text (must NOT trigger encrypted error)
	page := zlibCompress(t, []byte("BT /F1 12 Tf (Invoice /Encrypt test) Tj ET"))
	fmt.Fprintf(&buf, "3 0 obj\n<< /Filter /FlateDecode /Length %d >>\nstream\n", len(page))
	buf.Write(page)
	buf.WriteString("\nendstream\nendobj\n")

	if xmlBody != nil {
		payload := xmlBody
		filter := ""
		if compress {
			payload = zlibCompress(t, xmlBody)
			filter = " /Filter [/FlateDecode]"
		}
		if indirectLen {
			fmt.Fprintf(&buf, "12 0 obj\n<< /Type /EmbeddedFile /Subtype /text#2Fxml%s /Length 13 0 R >>\nstream\n", filter)
			buf.Write(payload)
			buf.WriteString("\nendstream\nendobj\n")
			fmt.Fprintf(&buf, "13 0 obj\n%d\nendobj\n", len(payload))
		} else {
			fmt.Fprintf(&buf, "12 0 obj\n<< /Type /EmbeddedFile /Subtype /text#2Fxml%s /Length %d >>\nstream\n", filter, len(payload))
			buf.Write(payload)
			buf.WriteString("\nendstream\nendobj\n")
		}
		if includeFilespec {
			uf := "(factur-x.xml)"
			if utf16UF {
				// UTF-16BE BOM + "factur-x.xml"
				var u16 []byte
				u16 = append(u16, 0xFE, 0xFF)
				for _, ch := range []byte("factur-x.xml") {
					u16 = append(u16, 0, ch)
				}
				uf = "<" + strings.ToUpper(hex.EncodeToString(u16)) + ">"
			}
			fmt.Fprintf(&buf, "11 0 obj\n<< /Type /Filespec /F (factur-x.xml) /UF %s /EF << /F 12 0 R /UF 12 0 R >> >>\nendobj\n", uf)
		}
	}

	buf.WriteString("trailer\n<< /Root 1 0 R >>\n%%EOF\n")
	return buf.Bytes()
}

func TestReadPDFValidVariants(t *testing.T) {
	tests := []struct {
		name            string
		compress        bool
		indirectLen     bool
		includeFilespec bool
		utf16UF         bool
	}{
		{"flate direct filespec", true, false, true, false},
		{"flate indirect length utf16 UF", true, true, true, true},
		{"uncompressed no filespec (ObjStm style)", false, false, false, false},
		{"uncompressed indirect length", false, true, true, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pdf := buildFacturXPDF(t, []byte(sampleFacturXSingle), tc.compress, tc.indirectLen, tc.includeFilespec, tc.utf16UF)
			res, err := ReadPDF("invoice.pdf", bytes.NewReader(pdf))
			if err != nil {
				t.Fatalf("ReadPDF error: %v", err)
			}
			if len(res.Errors) != 0 || len(res.Lines) != 1 {
				t.Fatalf("got lines=%+v errors=%+v", res.Lines, res.Errors)
			}
			l := res.Lines[0]
			if l.File != "invoice.pdf" || l.GrossMinor != 1842 || l.Currency != "EUR" || !l.BilledKWh.OK || l.BilledKWh.V != 31.45 {
				t.Errorf("got line = %+v", l)
			}
		})
	}
}

func TestReadPDFIncrementalUpdateUsesLatestRevision(t *testing.T) {
	base := buildFacturXPDF(t, []byte(sampleFacturXSingle), true, false, true, false)

	// Append an incremental update redefining object 12 0 obj with a corrected GrandTotalAmount (19.99).
	updatedXML := strings.Replace(sampleFacturXSingle, "<ram:GrandTotalAmount>18.42</ram:GrandTotalAmount>", "<ram:GrandTotalAmount>19.99</ram:GrandTotalAmount>", 1)
	compressed := zlibCompress(t, []byte(updatedXML))

	var buf bytes.Buffer
	buf.Write(base)
	fmt.Fprintf(&buf, "\n12 0 obj\n<< /Type /EmbeddedFile /Subtype /text#2Fxml /Filter /FlateDecode /Length %d >>\nstream\n", len(compressed))
	buf.Write(compressed)
	buf.WriteString("\nendstream\nendobj\n%%EOF\n")

	res, err := ReadPDF("revised.pdf", bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Lines) != 1 || res.Lines[0].GrossMinor != 1999 {
		t.Fatalf("got lines = %+v, want 1999 from latest revision", res.Lines)
	}
}

func TestReadPDFSkipsLargeNonXMLPageStream(t *testing.T) {
	// A PDF with a >4 MiB decompressed non-XML page drawing stream MUST still succeed
	// when a valid Factur-X attachment is present.
	bigPage := zlibCompress(t, bytes.Repeat([]byte("0 0 m 100 100 l S\n"), 260_000)) // ~4.7 MiB inflated
	xmlPayload := zlibCompress(t, []byte(sampleFacturXSingle))

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	fmt.Fprintf(&buf, "3 0 obj\n<< /Filter /FlateDecode /Length %d >>\nstream\n", len(bigPage))
	buf.Write(bigPage)
	buf.WriteString("\nendstream\nendobj\n")
	fmt.Fprintf(&buf, "12 0 obj\n<< /Type /EmbeddedFile /Filter /FlateDecode /Length %d >>\nstream\n", len(xmlPayload))
	buf.Write(xmlPayload)
	buf.WriteString("\nendstream\nendobj\n%%EOF\n")

	res, err := ReadPDF("large-graphics.pdf", bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Lines) != 1 || res.Lines[0].GrossMinor != 1842 {
		t.Fatalf("got lines = %+v", res.Lines)
	}
}

func TestReadPDFManyLargePageStreams(t *testing.T) {
	// Twenty page streams of ~4 MiB each would inflate past maxTotalPDFInflate if every
	// stream were decoded in full; only their first KiB is, so the invoice is still found.
	// In the bare-stream case, the invoice is placed BEFORE the page streams so reverse-order
	// scanning must peek all 20 page streams before reaching the invoice.
	bigPage := zlibCompress(t, bytes.Repeat([]byte("0 0 m 100 100 l S\n"), 230_000)) // ~4 MiB inflated
	xmlPayload := zlibCompress(t, []byte(sampleFacturXSingle))

	for _, tc := range []struct {
		name        string
		dict        string
		invoiceLast bool
	}{
		{"embedded file prioritized over pages", "/Type /EmbeddedFile ", true},
		{"bare stream scanned after 20 page streams", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			buf.WriteString("%PDF-1.7\n")
			writeInvoice := func() {
				fmt.Fprintf(&buf, "12 0 obj\n<< %s/Filter /FlateDecode /Length %d >>\nstream\n", tc.dict, len(xmlPayload))
				buf.Write(xmlPayload)
				buf.WriteString("\nendstream\nendobj\n")
			}
			if !tc.invoiceLast {
				writeInvoice()
			}
			for i := range 20 {
				fmt.Fprintf(&buf, "%d 0 obj\n<< /Filter /FlateDecode /Length %d >>\nstream\n", 100+i, len(bigPage))
				buf.Write(bigPage)
				buf.WriteString("\nendstream\nendobj\n")
			}
			if tc.invoiceLast {
				writeInvoice()
			}
			buf.WriteString("%%EOF\n")

			res, err := ReadPDF("long.pdf", bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(res.Lines) != 1 || res.Lines[0].GrossMinor != 1842 {
				t.Fatalf("got lines = %+v", res.Lines)
			}
		})
	}
}

func TestReadPDFHexEscapedFilterAndOversizedAuxXML(t *testing.T) {
	t.Run("hex-escaped FlateDecode filter name", func(t *testing.T) {
		xmlPayload := zlibCompress(t, []byte(sampleFacturXSingle))
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n")
		fmt.Fprintf(&buf, "12 0 obj\n<< /Type /EmbeddedFile /Filter /Flate#44ecode /Length %d >>\nstream\n", len(xmlPayload))
		buf.Write(xmlPayload)
		buf.WriteString("\nendstream\nendobj\n%%EOF\n")

		res, err := ReadPDF("escaped.pdf", bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Lines) != 1 || res.Lines[0].GrossMinor != 1842 {
			t.Fatalf("got lines = %+v", res.Lines)
		}
	})

	t.Run("oversized auxiliary embedded XML does not block valid invoice", func(t *testing.T) {
		xmlPayload := zlibCompress(t, []byte(sampleFacturXSingle))
		var aux bytes.Buffer
		aux.WriteString(`<?xml version="1.0"?><attachment><!-- `)
		aux.Write(bytes.Repeat([]byte("B"), MaxXMLBytes+1024))
		aux.WriteString(` --></attachment>`)
		auxPayload := zlibCompress(t, aux.Bytes())

		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n")
		// Valid invoice first (earlier order), oversized auxiliary XML second (tried first at priority 2).
		fmt.Fprintf(&buf, "10 0 obj\n<< /Type /EmbeddedFile /Filter /FlateDecode /Length %d >>\nstream\n", len(xmlPayload))
		buf.Write(xmlPayload)
		buf.WriteString("\nendstream\nendobj\n")
		fmt.Fprintf(&buf, "11 0 obj\n<< /Type /EmbeddedFile /Filter /FlateDecode /Length %d >>\nstream\n", len(auxPayload))
		buf.Write(auxPayload)
		buf.WriteString("\nendstream\nendobj\n%%EOF\n")

		res, err := ReadPDF("with-aux.pdf", bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Lines) != 1 || res.Lines[0].GrossMinor != 1842 {
			t.Fatalf("got lines = %+v", res.Lines)
		}
	})
}

func TestReadPDFErrors(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		_, err := ReadPDF("empty.pdf", strings.NewReader(""))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "empty") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("not a PDF", func(t *testing.T) {
		_, err := ReadPDF("fake.pdf", strings.NewReader("hello world"))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "not a PDF") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("plain PDF without embedded XML", func(t *testing.T) {
		pdf := buildFacturXPDF(t, nil, false, false, false, false)
		_, err := ReadPDF("plain.pdf", bytes.NewReader(pdf))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "Factur-X/ZUGFeRD") {
			t.Fatalf("err = %v, want helpful Factur-X/ZUGFeRD FormatError", err)
		}
	})

	t.Run("encrypted PDF", func(t *testing.T) {
		pdf := "%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R /Encrypt 2 0 R >>\n%%EOF\n"
		_, err := ReadPDF("locked.pdf", strings.NewReader(pdf))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "encrypted") {
			t.Fatalf("err = %v, want encrypted FormatError", err)
		}
	})

	t.Run("encrypted PDF rejected even with readable XML stream", func(t *testing.T) {
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n")
		fmt.Fprintf(&buf, "12 0 obj\n<< /Type /EmbeddedFile /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(sampleFacturXSingle), sampleFacturXSingle)
		buf.WriteString("trailer\n<< /Root 1 0 R /Encrypt 2 0 R >>\n%%EOF\n")
		_, err := ReadPDF("locked-with-xml.pdf", bytes.NewReader(buf.Bytes()))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "encrypted") {
			t.Fatalf("err = %v, want encrypted FormatError", err)
		}
	})

	t.Run("unexpected delimiter in dictionary does not hang", func(t *testing.T) {
		for _, bad := range []string{
			"%PDF-1.7\n1 0 obj\n<< /Foo ] >>\nendobj\n%%EOF\n",
			"%PDF-1.7\n1 0 obj\n<< /Filter [ ) ] >>\nendobj\n%%EOF\n",
			"%PDF-1.7\n1 0 obj\n<< /Type /Filespec /EF << /F ) >> >>\nendobj\n%%EOF\n",
		} {
			_, err := ReadPDF("bad-delim.pdf", strings.NewReader(bad))
			var fe *FormatError
			if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "unexpected delimiter") {
				t.Fatalf("input %q: err = %v, want unexpected delimiter FormatError", bad, err)
			}
		}
	})

	t.Run("unterminated dictionary does not rescan quadratically", func(t *testing.T) {
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n")
		for i := range 2000 {
			fmt.Fprintf(&buf, "%d 0 obj << /Type /Catalog\n", i+1)
		}
		_, err := ReadPDF("unterminated.pdf", bytes.NewReader(buf.Bytes()))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "unterminated") {
			t.Fatalf("err = %v, want unterminated dictionary FormatError", err)
		}
	})

	t.Run("XML decompression bomb", func(t *testing.T) {
		// Compresses 5 MiB of XML comment padding inside an EmbeddedFile stream into a few KB.
		var xmlBomb bytes.Buffer
		xmlBomb.WriteString(`<?xml version="1.0"?><CrossIndustryInvoice><!-- `)
		xmlBomb.Write(bytes.Repeat([]byte("A"), MaxXMLBytes+1024))
		xmlBomb.WriteString(` --></CrossIndustryInvoice>`)
		pdf := buildFacturXPDF(t, xmlBomb.Bytes(), true, false, true, false)
		_, err := ReadPDF("bomb.pdf", bytes.NewReader(pdf))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "exceeds") {
			t.Fatalf("err = %v, want exceeds FormatError", err)
		}
	})

	t.Run("embedded non-CII XML", func(t *testing.T) {
		pdf := buildFacturXPDF(t, []byte(`<?xml version="1.0"?><note>not an invoice</note>`), true, false, true, false)
		_, err := ReadPDF("other-xml.pdf", bytes.NewReader(pdf))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "Factur-X/ZUGFeRD") {
			t.Fatalf("err = %v, want Factur-X/ZUGFeRD FormatError", err)
		}
	})

	t.Run("multi-stream XML decompression bomb", func(t *testing.T) {
		// 18 non-CII XML streams of 4 MiB each compress to a few KB but exceed the 64 MiB cumulative cap.
		var bigXML bytes.Buffer
		bigXML.WriteString(`<?xml version="1.0"?><other><!-- `)
		bigXML.Write(bytes.Repeat([]byte("A"), MaxXMLBytes-100))
		bigXML.WriteString(` --></other>`)
		comp := zlibCompress(t, bigXML.Bytes())

		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n")
		for i := range 18 {
			fmt.Fprintf(&buf, "%d 0 obj\n<< /Filter /FlateDecode /Length %d >>\nstream\n", 10+i, len(comp))
			buf.Write(comp)
			buf.WriteString("\nendstream\nendobj\n")
		}
		buf.WriteString("%%EOF\n")

		_, err := ReadPDF("multi-bomb.pdf", bytes.NewReader(buf.Bytes()))
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "decompression limit") {
			t.Fatalf("err = %v, want decompression limit FormatError", err)
		}
	})
}
