package receipt

import (
	"errors"
	"strings"
	"testing"
	"time"

	"runsten/internal/core"
)

const sampleFacturXSingle = `<?xml version="1.0" encoding="UTF-8"?>
<rsm:CrossIndustryInvoice
  xmlns:rsm="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100"
  xmlns:ram="urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100"
  xmlns:udt="urn:un:unece:uncefact:data:standard:UnqualifiedDataType:100">
  <rsm:ExchangedDocument>
    <ram:ID>INV-2026-001</ram:ID>
    <ram:TypeCode>380</ram:TypeCode>
    <ram:IssueDateTime>
      <udt:DateTimeString format="102">20260930</udt:DateTimeString>
    </ram:IssueDateTime>
  </rsm:ExchangedDocument>
  <rsm:SupplyChainTradeTransaction>
    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument>
        <ram:LineID>1</ram:LineID>
        <ram:IncludedNote>
          <ram:Content>DC fast charge</ram:Content>
        </ram:IncludedNote>
      </ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct>
        <ram:Name>DC fast charge</ram:Name>
      </ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery>
        <ram:BilledQuantity unitCode="KWH">31.45</ram:BilledQuantity>
      </ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:ApplicableTradeTax>
          <ram:TypeCode>VAT</ram:TypeCode>
          <ram:CategoryCode>S</ram:CategoryCode>
          <ram:RateApplicablePercent>19.00</ram:RateApplicablePercent>
        </ram:ApplicableTradeTax>
        <ram:BillingSpecifiedPeriod>
          <ram:StartDateTime>
            <udt:DateTimeString>2026-09-28T18:30:00+02:00</udt:DateTimeString>
          </ram:StartDateTime>
          <ram:EndDateTime>
            <udt:DateTimeString>2026-09-28T19:15:00+02:00</udt:DateTimeString>
          </ram:EndDateTime>
        </ram:BillingSpecifiedPeriod>
        <ram:SpecifiedTradeSettlementLineMonetarySummation>
          <ram:LineTotalAmount>15.48</ram:LineTotalAmount>
        </ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>
    <ram:ApplicableHeaderTradeAgreement>
      <ram:SellerTradeParty>
        <ram:Name>EnBW mobility+</ram:Name>
      </ram:SellerTradeParty>
    </ram:ApplicableHeaderTradeAgreement>
    <ram:ApplicableHeaderTradeDelivery>
      <ram:ShipToTradeParty>
        <ram:PostalTradeAddress>
          <ram:LineOne>Am Mantel 1</ram:LineOne>
          <ram:CityName>Bruchsal</ram:CityName>
        </ram:PostalTradeAddress>
      </ram:ShipToTradeParty>
    </ram:ApplicableHeaderTradeDelivery>
    <ram:ApplicableHeaderTradeSettlement>
      <ram:InvoiceCurrencyCode>EUR</ram:InvoiceCurrencyCode>
      <ram:SpecifiedTradeSettlementHeaderMonetarySummation>
        <ram:GrandTotalAmount>18.42</ram:GrandTotalAmount>
      </ram:SpecifiedTradeSettlementHeaderMonetarySummation>
    </ram:ApplicableHeaderTradeSettlement>
  </rsm:SupplyChainTradeTransaction>
</rsm:CrossIndustryInvoice>`

func TestReadCIISingleAndCrossFormatFingerprint(t *testing.T) {
	// Include UTF-8 BOM to ensure BOM stripping works on XML too.
	res, err := ReadCII("enbw.xml", strings.NewReader("\xEF\xBB\xBF"+sampleFacturXSingle))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("unexpected row errors: %+v", res.Errors)
	}
	if len(res.Lines) != 1 {
		t.Fatalf("len(Lines) = %d, want 1", len(res.Lines))
	}

	l := res.Lines[0]
	if l.File != "enbw.xml" || l.Row != 1 ||
		l.Start.DateOnly || !l.Start.Time.Equal(time.Date(2026, 9, 28, 16, 30, 0, 0, time.UTC)) ||
		!l.End.OK || l.End.V.DateOnly || !l.End.V.Time.Equal(time.Date(2026, 9, 28, 17, 15, 0, 0, time.UTC)) ||
		l.GrossMinor != 1842 || l.GrossMajor != 18.42 || l.Currency != "EUR" ||
		!l.BilledKWh.OK || l.BilledKWh.V != 31.45 ||
		l.SellerName != "EnBW mobility+" ||
		l.DeliveryLocation != "Am Mantel 1, Bruchsal" ||
		l.LineNote != "DC fast charge" {
		t.Fatalf("got line = %+v", l)
	}

	// Cross-format deduplication: equivalent Runsten CSV row produces the exact same fingerprint.
	csvInput := "billing_period_start,billing_period_end,gross_amount,currency_code,billed_quantity_kwh,seller_name,delivery_location,line_note\n" +
		"2026-09-28T18:30:00+02:00,2026-09-28T19:15:00+02:00,18.42,EUR,31.45,EnBW mobility+,\"Am Mantel 1, Bruchsal\",DC fast charge\n"
	csvRes, err := ReadCSV("enbw.csv", strings.NewReader(csvInput))
	if err != nil {
		t.Fatalf("ReadCSV error: %v", err)
	}
	if got, want := core.ReceiptFingerprint(l), core.ReceiptFingerprint(csvRes.Lines[0]); got != want {
		t.Errorf("fingerprint mismatch between Factur-X and CSV: %s != %s", got, want)
	}
}

func TestReadCIIMultiLineMergeAndDateFormats(t *testing.T) {
	// Tests:
	// - Lines 1+2: timestamped energy (KWH) + idle fee (MIN) with identical period -> merged, exact VAT sum before rounding
	// - Lines 3+4: date-only (format 102) energy (WHR -> kWh) + adjacent start fee -> merged
	// - Line 5: second date-only KWH session on the same day -> NOT merged with lines 3+4
	// - Line 6: format 203 (no TZ) downgraded safely to DateOnly, tax-exempt (0% VAT)
	// - Line 7: format 205 compact offset timestamp, line-level ShipTo overriding header
	// - Line 8: no line period -> falls back to header BillingSpecifiedPeriod (never merged with line 9)
	// - Line 9: also falls back to header period -> stays separate
	xmlDoc := `<?xml version="1.0" encoding="UTF-8"?>
<rsm:CrossIndustryInvoice
  xmlns:rsm="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100"
  xmlns:ram="urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100"
  xmlns:udt="urn:un:unece:uncefact:data:standard:UnqualifiedDataType:100">
  <rsm:ExchangedDocument>
    <ram:ID>STMT-2026-09</ram:ID>
    <ram:TypeCode>380</ram:TypeCode>
    <ram:IssueDateTime><udt:DateTimeString format="102">20261001</udt:DateTimeString></ram:IssueDateTime>
  </rsm:ExchangedDocument>
  <rsm:SupplyChainTradeTransaction>
    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>1</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>DC Energy</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode="KWH">20.0</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:ApplicableTradeTax><ram:RateApplicablePercent>19</ram:RateApplicablePercent></ram:ApplicableTradeTax>
        <ram:BillingSpecifiedPeriod>
          <ram:StartDateTime><udt:DateTimeString>2026-09-10T10:00:00Z</udt:DateTimeString></ram:StartDateTime>
          <ram:EndDateTime><udt:DateTimeString>2026-09-10T10:30:00Z</udt:DateTimeString></ram:EndDateTime>
        </ram:BillingSpecifiedPeriod>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>10.00</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>

    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>2</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>Blocking fee</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode="MIN">5</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:ApplicableTradeTax><ram:RateApplicablePercent>19</ram:RateApplicablePercent></ram:ApplicableTradeTax>
        <ram:BillingSpecifiedPeriod>
          <ram:StartDateTime><udt:DateTimeString>2026-09-10T10:00:00Z</udt:DateTimeString></ram:StartDateTime>
          <ram:EndDateTime><udt:DateTimeString>2026-09-10T10:30:00Z</udt:DateTimeString></ram:EndDateTime>
        </ram:BillingSpecifiedPeriod>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>0.50</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>

    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>3</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>AC Energy</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode="WHR">11500</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:ApplicableTradeTax><ram:RateApplicablePercent>20</ram:RateApplicablePercent></ram:ApplicableTradeTax>
        <ram:BillingSpecifiedPeriod>
          <ram:StartDateTime><udt:DateTimeString format="102">20260912</udt:DateTimeString></ram:StartDateTime>
          <ram:EndDateTime><udt:DateTimeString format="102">20260912</udt:DateTimeString></ram:EndDateTime>
        </ram:BillingSpecifiedPeriod>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>5.00</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>

    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>4</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>Session fee</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode="C62">1</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:ApplicableTradeTax><ram:RateApplicablePercent>20</ram:RateApplicablePercent></ram:ApplicableTradeTax>
        <ram:BillingSpecifiedPeriod>
          <ram:StartDateTime><udt:DateTimeString format="102">20260912</udt:DateTimeString></ram:StartDateTime>
          <ram:EndDateTime><udt:DateTimeString format="102">20260912</udt:DateTimeString></ram:EndDateTime>
        </ram:BillingSpecifiedPeriod>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>1.00</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>

    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>5</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>Second session same day</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode="KWH">15.0</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:ApplicableTradeTax><ram:RateApplicablePercent>20</ram:RateApplicablePercent></ram:ApplicableTradeTax>
        <ram:BillingSpecifiedPeriod>
          <ram:StartDateTime><udt:DateTimeString format="102">20260912</udt:DateTimeString></ram:StartDateTime>
          <ram:EndDateTime><udt:DateTimeString format="102">20260912</udt:DateTimeString></ram:EndDateTime>
        </ram:BillingSpecifiedPeriod>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>7.50</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>

    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>6</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>Naive time session</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode="KWH">10</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:ApplicableTradeTax><ram:CategoryCode>E</ram:CategoryCode></ram:ApplicableTradeTax>
        <ram:BillingSpecifiedPeriod>
          <ram:StartDateTime><udt:DateTimeString format="203">202609151430</udt:DateTimeString></ram:StartDateTime>
        </ram:BillingSpecifiedPeriod>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>4.20</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>

    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>7</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>Compact offset</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery>
        <ram:BilledQuantity unitCode="KWH">25</ram:BilledQuantity>
        <ram:ShipToTradeParty>
          <ram:Name>Ionity Station</ram:Name>
          <ram:PostalTradeAddress><ram:CityName>Munich</ram:CityName></ram:PostalTradeAddress>
        </ram:ShipToTradeParty>
      </ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:ApplicableTradeTax><ram:RateApplicablePercent>0</ram:RateApplicablePercent></ram:ApplicableTradeTax>
        <ram:BillingSpecifiedPeriod>
          <ram:StartDateTime><udt:DateTimeString format="205">202609181830+0200</udt:DateTimeString></ram:StartDateTime>
        </ram:BillingSpecifiedPeriod>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>12.00</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>

    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>8</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>Header fallback A</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode="KWH">8</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>3.00</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>

    <ram:IncludedSupplyChainTradeLineItem>
      <ram:AssociatedDocumentLineDocument><ram:LineID>9</ram:LineID></ram:AssociatedDocumentLineDocument>
      <ram:SpecifiedTradeProduct><ram:Name>Monthly subscription</ram:Name></ram:SpecifiedTradeProduct>
      <ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode="MON">1</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery>
      <ram:SpecifiedLineTradeSettlement>
        <ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>5.00</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>
      </ram:SpecifiedLineTradeSettlement>
    </ram:IncludedSupplyChainTradeLineItem>

    <ram:ApplicableHeaderTradeAgreement>
      <ram:SellerTradeParty><ram:Name>ChargeNet</ram:Name></ram:SellerTradeParty>
    </ram:ApplicableHeaderTradeAgreement>
    <ram:ApplicableHeaderTradeDelivery>
      <ram:ShipToTradeParty><ram:PostalTradeAddress><ram:CityName>Berlin</ram:CityName></ram:PostalTradeAddress></ram:ShipToTradeParty>
    </ram:ApplicableHeaderTradeDelivery>
    <ram:ApplicableHeaderTradeSettlement>
      <ram:InvoiceCurrencyCode>EUR</ram:InvoiceCurrencyCode>
      <ram:ApplicableTradeTax><ram:RateApplicablePercent>19</ram:RateApplicablePercent></ram:ApplicableTradeTax>
      <ram:BillingSpecifiedPeriod>
        <ram:StartDateTime><udt:DateTimeString format="102">20260901</udt:DateTimeString></ram:StartDateTime>
        <ram:EndDateTime><udt:DateTimeString format="102">20260930</udt:DateTimeString></ram:EndDateTime>
      </ram:BillingSpecifiedPeriod>
    </ram:ApplicableHeaderTradeSettlement>
  </rsm:SupplyChainTradeTransaction>
</rsm:CrossIndustryInvoice>`

	res, err := ReadCII("monthly.xml", strings.NewReader(xmlDoc))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("unexpected row errors: %+v", res.Errors)
	}
	// 9 input lines -> 7 sessions (1+2 merged, 3+4 merged, 5..9 separate).
	if len(res.Lines) != 7 {
		t.Fatalf("len(Lines) = %d, want 7: %+v", len(res.Lines), res.Lines)
	}

	// Session 0 (merged 1+2): (10.00 + 0.50) * 1.19 = 12.495 -> 1250 minor (half-up).
	s0 := res.Lines[0]
	if s0.Row != 1 || s0.GrossMinor != 1250 || !s0.BilledKWh.OK || s0.BilledKWh.V != 20.0 || s0.LineNote != "DC Energy + Blocking fee" {
		t.Errorf("session 0 = %+v", s0)
	}

	// Session 1 (merged 3+4): (5.00 + 1.00) * 1.20 = 7.20, 11500 WHR = 11.5 kWh.
	s1 := res.Lines[1]
	if s1.Row != 3 || !s1.Start.DateOnly || s1.GrossMinor != 720 || !s1.BilledKWh.OK || s1.BilledKWh.V != 11.5 || s1.LineNote != "AC Energy + Session fee" {
		t.Errorf("session 1 = %+v", s1)
	}

	// Session 2 (line 5): separate KWH session on same day -> 7.50 * 1.20 = 9.00.
	s2 := res.Lines[2]
	if s2.Row != 5 || s2.GrossMinor != 900 || !s2.BilledKWh.OK || s2.BilledKWh.V != 15.0 {
		t.Errorf("session 2 = %+v", s2)
	}

	// Session 3 (line 6): format 203 downgraded to DateOnly 2026-09-15, exempt VAT (0%).
	s3 := res.Lines[3]
	if s3.Row != 6 || !s3.Start.DateOnly || !s3.Start.Time.Equal(time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC)) || s3.GrossMinor != 420 {
		t.Errorf("session 3 = %+v", s3)
	}

	// Session 4 (line 7): format 205 compact offset -> 16:30 UTC, line ShipTo overrides Berlin.
	s4 := res.Lines[4]
	if s4.Row != 7 || s4.Start.DateOnly || !s4.Start.Time.Equal(time.Date(2026, 9, 18, 16, 30, 0, 0, time.UTC)) ||
		s4.DeliveryLocation != "Ionity Station, Munich" || s4.GrossMinor != 1200 {
		t.Errorf("session 4 = %+v", s4)
	}

	// Sessions 5 & 6 (lines 8 & 9): header fallback period, header VAT 19% fallback, NOT merged!
	s5, s6 := res.Lines[5], res.Lines[6]
	if s5.Row != 8 || s5.GrossMinor != 357 || !s5.BilledKWh.OK || s5.DeliveryLocation != "Berlin" {
		t.Errorf("session 5 = %+v", s5)
	}
	if s6.Row != 9 || s6.GrossMinor != 595 || s6.BilledKWh.OK {
		t.Errorf("session 6 = %+v", s6)
	}
}

func TestReadCIIMinimumProfileAndZeroDigitCurrency(t *testing.T) {
	// Factur-X MINIMUM / BASIC WL: no IncludedSupplyChainTradeLineItem, only header summation.
	xmlDoc := `<?xml version="1.0" encoding="UTF-8"?>
<CrossIndustryInvoice xmlns="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100">
  <ExchangedDocument>
    <ID>REC-42</ID>
    <TypeCode>380</TypeCode>
    <IssueDateTime><DateTimeString format="102">20260930</DateTimeString></IssueDateTime>
    <IncludedNote><Content>Fast charging Reykjavik</Content></IncludedNote>
  </ExchangedDocument>
  <SupplyChainTradeTransaction>
    <ApplicableHeaderTradeAgreement>
      <SellerTradeParty><Name>ON Power</Name></SellerTradeParty>
    </ApplicableHeaderTradeAgreement>
    <ApplicableHeaderTradeDelivery>
      <ActualDeliverySupplyChainEvent>
        <OccurrenceDateTime><DateTimeString format="102">20260929</DateTimeString></OccurrenceDateTime>
      </ActualDeliverySupplyChainEvent>
    </ApplicableHeaderTradeDelivery>
    <ApplicableHeaderTradeSettlement>
      <InvoiceCurrencyCode>ISK</InvoiceCurrencyCode>
      <SpecifiedTradeSettlementHeaderMonetarySummation>
        <GrandTotalAmount>2500.5</GrandTotalAmount>
      </SpecifiedTradeSettlementHeaderMonetarySummation>
    </ApplicableHeaderTradeSettlement>
  </SupplyChainTradeTransaction>
</CrossIndustryInvoice>`

	res, err := ReadCII("minimum.xml", strings.NewReader(xmlDoc))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Lines) != 1 || len(res.Errors) != 0 {
		t.Fatalf("got lines=%+v errors=%+v", res.Lines, res.Errors)
	}
	l := res.Lines[0]
	if l.Row != 1 || l.Currency != "ISK" || l.GrossMinor != 2501 || l.GrossMajor != 2501 ||
		!l.Start.DateOnly || !l.Start.Time.Equal(time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC)) ||
		l.SellerName != "ON Power" || l.LineNote != "Fast charging Reykjavik" {
		t.Errorf("minimum line = %+v", l)
	}
}

func TestReadCIIFormatErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"empty", "   ", "file is empty"},
		{"invalid utf8", "<CrossIndustryInvoice>\xff</CrossIndustryInvoice>", "not valid UTF-8"},
		{"nul byte", "<CrossIndustryInvoice>\x00</CrossIndustryInvoice>", "NUL"},
		{"malformed xml", "<CrossIndustryInvoice><unclosed></CrossIndustryInvoice>", "malformed XML"},
		{"wrong root UBL", `<?xml version="1.0"?><Invoice xmlns="urn:oasis:names:specification:ubl:schema:xsd:Invoice-2"/>`, "not an EN 16931 CrossIndustryInvoice"},
		{"wrong namespace", `<CrossIndustryInvoice xmlns="urn:example:other"/>`, "not an EN 16931 CrossIndustryInvoice"},
		{"credit note 381", `<CrossIndustryInvoice><ExchangedDocument><TypeCode>381</TypeCode></ExchangedDocument><SupplyChainTradeTransaction><ApplicableHeaderTradeSettlement><InvoiceCurrencyCode>EUR</InvoiceCurrencyCode></ApplicableHeaderTradeSettlement></SupplyChainTradeTransaction></CrossIndustryInvoice>`, "credit notes"},
		{"bad currency", `<CrossIndustryInvoice><SupplyChainTradeTransaction><ApplicableHeaderTradeSettlement><InvoiceCurrencyCode>EURO</InvoiceCurrencyCode></ApplicableHeaderTradeSettlement></SupplyChainTradeTransaction></CrossIndustryInvoice>`, "InvoiceCurrencyCode"},
		{"no lines no grand total", `<CrossIndustryInvoice><SupplyChainTradeTransaction><ApplicableHeaderTradeSettlement><InvoiceCurrencyCode>EUR</InvoiceCurrencyCode></ApplicableHeaderTradeSettlement></SupplyChainTradeTransaction></CrossIndustryInvoice>`, "no line items and no grand total"},
		{"header only no date", `<CrossIndustryInvoice><SupplyChainTradeTransaction><ApplicableHeaderTradeSettlement><InvoiceCurrencyCode>EUR</InvoiceCurrencyCode><SpecifiedTradeSettlementHeaderMonetarySummation><GrandTotalAmount>10.00</GrandTotalAmount></SpecifiedTradeSettlementHeaderMonetarySummation></ApplicableHeaderTradeSettlement></SupplyChainTradeTransaction></CrossIndustryInvoice>`, "no billing period"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadCII("bad.xml", strings.NewReader(tc.body))
			var fe *FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("err = %v, want *FormatError", err)
			}
			if !strings.Contains(fe.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", fe.Error(), tc.want)
			}
		})
	}
}

func TestReadCIIRowErrors(t *testing.T) {
	xmlDoc := `<?xml version="1.0" encoding="UTF-8"?>
<CrossIndustryInvoice xmlns="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100">
  <ExchangedDocument>
    <TypeCode>380</TypeCode>
    <IssueDateTime><DateTimeString format="102">20260930</DateTimeString></IssueDateTime>
  </ExchangedDocument>
  <SupplyChainTradeTransaction>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeSettlement>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>-5.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>120</RateApplicablePercent></ApplicableTradeTax>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>10.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeSettlement>
        <BillingSpecifiedPeriod>
          <StartDateTime><DateTimeString format="102">20260929</DateTimeString></StartDateTime>
          <EndDateTime><DateTimeString format="102">20260928</DateTimeString></EndDateTime>
        </BillingSpecifiedPeriod>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>10.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeDelivery><BilledQuantity unitCode="KWH">600</BilledQuantity></SpecifiedLineTradeDelivery>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>19</RateApplicablePercent></ApplicableTradeTax>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>10.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeDelivery><BilledQuantity unitCode="KWH">25.5</BilledQuantity></SpecifiedLineTradeDelivery>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>19</RateApplicablePercent></ApplicableTradeTax>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>10.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <ApplicableHeaderTradeSettlement>
      <InvoiceCurrencyCode>EUR</InvoiceCurrencyCode>
    </ApplicableHeaderTradeSettlement>
  </SupplyChainTradeTransaction>
</CrossIndustryInvoice>`

	res, err := ReadCII("mixed.xml", strings.NewReader(xmlDoc))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Lines) != 1 || res.Lines[0].Row != 5 || res.Lines[0].GrossMinor != 1190 {
		t.Fatalf("valid lines = %+v, want 1 line at row 5 (1190)", res.Lines)
	}
	wantErrs := []struct {
		row int
		sub string
	}{
		{1, "LineTotalAmount"},
		{2, "RateApplicablePercent"},
		{3, "EndDateTime"},
		{4, "BilledQuantity"},
	}
	if len(res.Errors) != len(wantErrs) {
		t.Fatalf("len(Errors) = %d, want %d: %+v", len(res.Errors), len(wantErrs), res.Errors)
	}
	for i, w := range wantErrs {
		if res.Errors[i].Row != w.row || !strings.Contains(res.Errors[i].Message, w.sub) {
			t.Errorf("error %d = %+v, want row %d containing %q", i, res.Errors[i], w.row, w.sub)
		}
	}
}

func TestReadCIILineWithoutTax(t *testing.T) {
	doc := func(lineTax, headerTaxes string) string {
		return `<CrossIndustryInvoice xmlns="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100">
  <ExchangedDocument>
    <TypeCode>380</TypeCode>
    <IssueDateTime><DateTimeString format="102">20260930</DateTimeString></IssueDateTime>
  </ExchangedDocument>
  <SupplyChainTradeTransaction>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeDelivery><BilledQuantity unitCode="KWH">20</BilledQuantity></SpecifiedLineTradeDelivery>
      <SpecifiedLineTradeSettlement>
        ` + lineTax + `
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>10.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <ApplicableHeaderTradeSettlement>
      <InvoiceCurrencyCode>EUR</InvoiceCurrencyCode>
      ` + headerTaxes + `
    </ApplicableHeaderTradeSettlement>
  </SupplyChainTradeTransaction>
</CrossIndustryInvoice>`
	}

	tests := []struct {
		name        string
		lineTax     string
		headerTaxes string
		wantMinor   int64
		wantErr     bool
	}{
		{"no header tax", ``, ``, 0, true},
		{
			"several header rates",
			``,
			`<ApplicableTradeTax><RateApplicablePercent>19</RateApplicablePercent></ApplicableTradeTax>
      <ApplicableTradeTax><RateApplicablePercent>7</RateApplicablePercent></ApplicableTradeTax>`,
			0, true,
		},
		{
			"mixed taxed and exempt header",
			``,
			`<ApplicableTradeTax><CategoryCode>S</CategoryCode><RateApplicablePercent>19</RateApplicablePercent></ApplicableTradeTax>
      <ApplicableTradeTax><CategoryCode>E</CategoryCode></ApplicableTradeTax>`,
			0, true,
		},
		{
			"line category S without rate and no header tax",
			`<ApplicableTradeTax><CategoryCode>S</CategoryCode></ApplicableTradeTax>`,
			``,
			0, true,
		},
		{
			"line category S without rate uses single header rate",
			`<ApplicableTradeTax><CategoryCode>S</CategoryCode></ApplicableTradeTax>`,
			`<ApplicableTradeTax><CategoryCode>S</CategoryCode><RateApplicablePercent>19</RateApplicablePercent></ApplicableTradeTax>`,
			1190, false,
		},
		{
			"single header rate",
			``,
			`<ApplicableTradeTax><RateApplicablePercent>19</RateApplicablePercent></ApplicableTradeTax>`,
			1190, false,
		},
		{
			"header tax without rate",
			``,
			`<ApplicableTradeTax><CategoryCode>O</CategoryCode></ApplicableTradeTax>`,
			1000, false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ReadCII("tax.xml", strings.NewReader(doc(tc.lineTax, tc.headerTaxes)))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr {
				if len(res.Lines) != 0 || len(res.Errors) != 1 || !strings.Contains(res.Errors[0].Message, "RateApplicablePercent") {
					t.Fatalf("got lines %+v, errors %+v; want one RateApplicablePercent row error", res.Lines, res.Errors)
				}
				return
			}
			if len(res.Errors) != 0 || len(res.Lines) != 1 || res.Lines[0].GrossMinor != tc.wantMinor {
				t.Fatalf("got lines %+v, errors %+v; want one line of %d", res.Lines, res.Errors, tc.wantMinor)
			}
		})
	}
}

func TestReadCIIMergeEdgeCasesAndTrailingXML(t *testing.T) {
	t.Run("trailing XML element rejected, trailing comment accepted", func(t *testing.T) {
		if _, err := ReadCII("comment.xml", strings.NewReader(sampleFacturXSingle+"\n<!-- trailing comment -->\n")); err != nil {
			t.Fatalf("trailing comment should succeed: %v", err)
		}
		for _, suffix := range []string{"<extra/>", "garbage", "<unclosed"} {
			_, err := ReadCII("trailing.xml", strings.NewReader(sampleFacturXSingle+suffix))
			var fe *FormatError
			if !errors.As(err, &fe) || !strings.Contains(fe.Error(), "malformed XML") {
				t.Fatalf("suffix %q: err = %v, want malformed XML FormatError", suffix, err)
			}
		}
	})

	t.Run("leading plus sign on amounts", func(t *testing.T) {
		doc := strings.Replace(sampleFacturXSingle, "<ram:LineTotalAmount>15.48</ram:LineTotalAmount>", "<ram:LineTotalAmount>+15.48</ram:LineTotalAmount>", 1)
		doc = strings.Replace(doc, "<ram:GrandTotalAmount>18.42</ram:GrandTotalAmount>", "<ram:GrandTotalAmount>+18.42</ram:GrandTotalAmount>", 1)
		res, err := ReadCII("plus.xml", strings.NewReader(doc))
		if err != nil || len(res.Errors) != 0 || len(res.Lines) != 1 || res.Lines[0].GrossMinor != 1842 {
			t.Fatalf("got res=%+v err=%v", res, err)
		}
	})

	t.Run("ambiguous timestamped fee stays separate when two stations match", func(t *testing.T) {
		xmlDoc := `<CrossIndustryInvoice xmlns="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100">
  <ExchangedDocument><TypeCode>380</TypeCode><IssueDateTime><DateTimeString format="102">20260930</DateTimeString></IssueDateTime></ExchangedDocument>
  <SupplyChainTradeTransaction>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeDelivery>
        <BilledQuantity unitCode="KWH">10</BilledQuantity>
        <ShipToTradeParty><Name>Station A</Name></ShipToTradeParty>
      </SpecifiedLineTradeDelivery>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>19</RateApplicablePercent></ApplicableTradeTax>
        <BillingSpecifiedPeriod><StartDateTime><DateTimeString>2026-09-10T10:00:00Z</DateTimeString></StartDateTime></BillingSpecifiedPeriod>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>5.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeDelivery>
        <BilledQuantity unitCode="KWH">12</BilledQuantity>
        <ShipToTradeParty><Name>Station B</Name></ShipToTradeParty>
      </SpecifiedLineTradeDelivery>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>19</RateApplicablePercent></ApplicableTradeTax>
        <BillingSpecifiedPeriod><StartDateTime><DateTimeString>2026-09-10T10:00:00Z</DateTimeString></StartDateTime></BillingSpecifiedPeriod>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>6.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedTradeProduct><Name>Session fee</Name></SpecifiedTradeProduct>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>19</RateApplicablePercent></ApplicableTradeTax>
        <BillingSpecifiedPeriod><StartDateTime><DateTimeString>2026-09-10T10:00:00Z</DateTimeString></StartDateTime></BillingSpecifiedPeriod>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>1.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <ApplicableHeaderTradeSettlement><InvoiceCurrencyCode>EUR</InvoiceCurrencyCode></ApplicableHeaderTradeSettlement>
  </SupplyChainTradeTransaction>
</CrossIndustryInvoice>`
		res, err := ReadCII("ambiguous-fee.xml", strings.NewReader(xmlDoc))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Errors) != 0 || len(res.Lines) != 3 {
			t.Fatalf("got lines=%+v errors=%+v, want 3 separate lines", res.Lines, res.Errors)
		}
	})

	t.Run("rejected row breaks date-only adjacency", func(t *testing.T) {
		xmlDoc := `<CrossIndustryInvoice xmlns="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100">
  <ExchangedDocument><TypeCode>380</TypeCode><IssueDateTime><DateTimeString format="102">20260930</DateTimeString></IssueDateTime></ExchangedDocument>
  <SupplyChainTradeTransaction>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeDelivery><BilledQuantity unitCode="KWH">10</BilledQuantity></SpecifiedLineTradeDelivery>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>0</RateApplicablePercent></ApplicableTradeTax>
        <BillingSpecifiedPeriod><StartDateTime><DateTimeString format="102">20260912</DateTimeString></StartDateTime></BillingSpecifiedPeriod>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>5.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeDelivery><BilledQuantity unitCode="KWH">600</BilledQuantity></SpecifiedLineTradeDelivery>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>0</RateApplicablePercent></ApplicableTradeTax>
        <BillingSpecifiedPeriod><StartDateTime><DateTimeString format="102">20260912</DateTimeString></StartDateTime></BillingSpecifiedPeriod>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>9.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedTradeProduct><Name>Fee</Name></SpecifiedTradeProduct>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>0</RateApplicablePercent></ApplicableTradeTax>
        <BillingSpecifiedPeriod><StartDateTime><DateTimeString format="102">20260912</DateTimeString></StartDateTime></BillingSpecifiedPeriod>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>1.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <ApplicableHeaderTradeSettlement><InvoiceCurrencyCode>EUR</InvoiceCurrencyCode></ApplicableHeaderTradeSettlement>
  </SupplyChainTradeTransaction>
</CrossIndustryInvoice>`
		res, err := ReadCII("gap.xml", strings.NewReader(xmlDoc))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Errors) != 1 || len(res.Lines) != 2 || res.Lines[0].GrossMinor != 500 || res.Lines[1].GrossMinor != 100 {
			t.Fatalf("got lines=%+v errors=%+v, want 2 unmerged lines (500, 100) and 1 error", res.Lines, res.Errors)
		}
	})

	t.Run("delivery date alone is not treated as explicit billing period for merge", func(t *testing.T) {
		xmlDoc := `<CrossIndustryInvoice xmlns="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100">
  <ExchangedDocument><TypeCode>380</TypeCode><IssueDateTime><DateTimeString format="102">20260930</DateTimeString></IssueDateTime></ExchangedDocument>
  <SupplyChainTradeTransaction>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedLineTradeDelivery>
        <BilledQuantity unitCode="KWH">10</BilledQuantity>
        <ActualDeliverySupplyChainEvent><OccurrenceDateTime><DateTimeString format="102">20260912</DateTimeString></OccurrenceDateTime></ActualDeliverySupplyChainEvent>
      </SpecifiedLineTradeDelivery>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>0</RateApplicablePercent></ApplicableTradeTax>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>5.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <IncludedSupplyChainTradeLineItem>
      <SpecifiedTradeProduct><Name>Fee</Name></SpecifiedTradeProduct>
      <SpecifiedLineTradeDelivery>
        <ActualDeliverySupplyChainEvent><OccurrenceDateTime><DateTimeString format="102">20260912</DateTimeString></OccurrenceDateTime></ActualDeliverySupplyChainEvent>
      </SpecifiedLineTradeDelivery>
      <SpecifiedLineTradeSettlement>
        <ApplicableTradeTax><RateApplicablePercent>0</RateApplicablePercent></ApplicableTradeTax>
        <SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>1.00</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation>
      </SpecifiedLineTradeSettlement>
    </IncludedSupplyChainTradeLineItem>
    <ApplicableHeaderTradeSettlement><InvoiceCurrencyCode>EUR</InvoiceCurrencyCode></ApplicableHeaderTradeSettlement>
  </SupplyChainTradeTransaction>
</CrossIndustryInvoice>`
		res, err := ReadCII("delivery-date.xml", strings.NewReader(xmlDoc))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Errors) != 0 || len(res.Lines) != 2 {
			t.Fatalf("got lines=%+v errors=%+v, want 2 unmerged lines", res.Lines, res.Errors)
		}
	})
}
