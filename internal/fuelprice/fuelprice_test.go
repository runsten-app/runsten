package fuelprice

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"runsten/internal/core"
	"runsten/internal/platform/clock"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

const (
	workbookXML = `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Prices wo taxes" sheetId="3" r:id="rId2"/><sheet name="Prices with taxes" sheetId="2" r:id="rId1"/></sheets></workbook>`
	relsXML     = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId2" Target="worksheets/sheet2.xml"/><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`
	// Invented prices, in the layout of the bulletin: the names, the products, the units,
	// then the weeks, the latest first. 46377 is Monday 21 December 2026.
	stringsXML = `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>Consumer prices</t></si><si><t>FR_price_with_tax_euro95</t></si><si><t>FR_price_with_tax_diesel</t></si><si><r><t>SE_exchange</t></r><r><t>_rate</t></r></si><si><t>SE_price_with_tax_euro95</t></si><si><t>Euro-super 95  (I)</t></si><si><t>1000 l</t></si><si><t>N.A.</t></si></sst>`
	sheetXML   = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
<row r="1"><c r="A1" t="s"><v>0</v></c><c r="C1" t="s"><v>1</v></c><c r="D1" t="s"><v>2</v></c><c r="AA1" t="s"><v>3</v></c><c r="AB1" t="s"><v>4</v></c></row>
<row r="2"><c r="C2" t="s"><v>5</v></c></row>
<row r="3"><c r="A3" t="s"><v>0</v></c><c r="C3" t="s"><v>6</v></c></row>
<row r="4"><c r="A4"><v>46377</v></c><c r="C4"><v>1900</v></c><c r="D4"><v>1.7E3</v></c><c r="AA4"><v>0.1</v></c><c r="AB4"><v>1600</v></c></row>
<row r="5"><c r="A5"><v>46370</v></c><c r="C5"><v>1800</v></c><c r="D5" t="s"><v>7</v></c><c r="AA5"><v>0.08</v></c><c r="AB5"><v>12</v></c></row>
<row r="6"><c r="A6"><v>46328</v></c><c r="C6"><v>1500</v></c><c r="AA6"><v>0.08</v></c><c r="AB6"><v>1200</v></c></row>
<row r="7"><c r="A7"/><c r="C7"/></row>
</sheetData></worksheet>`
)

// parts are those of the workbook, but for the changes.
func parts(changes map[string]string) map[string]string {
	out := map[string]string{
		"xl/workbook.xml": workbookXML, "xl/_rels/workbook.xml.rels": relsXML,
		"xl/sharedStrings.xml": stringsXML, "xl/worksheets/sheet1.xml": sheetXML,
	}
	for k, v := range changes {
		out[k] = v
	}
	return out
}

func workbook(t *testing.T, changes map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, content := range parts(changes) {
		if content == "" {
			continue
		}
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// server serves what answer gives.
func server(t *testing.T, answer func() (int, []byte)) *Bulletin {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.String() != "/bulletin" || r.Header.Get("User-Agent") != UserAgent {
			t.Errorf("asked for %s as %q", r.URL, r.Header.Get("User-Agent"))
		}
		status, body := answer()
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/bulletin", wanted(true), srv.Client(), clock.NewManual(day("2026-12-26")), quiet)
}

// wanted is an Accounts that answers it.
type wanted bool

func (w wanted) FuelPricesWanted(context.Context) (bool, error) { return bool(w), nil }

func TestAverage(t *testing.T) {
	b := server(t, func() (int, []byte) { return http.StatusOK, workbook(t, nil) })
	if _, gap := b.Average("FR", core.Petrol, "EUR", day("2026-12-24")); gap != core.GapPending {
		t.Errorf("before any read: %q", gap)
	}
	if err := b.read(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, country string
		kind          core.FuelKind
		currency, at  string
		week          string
		want          float64
		gap           core.EstimateGap
	}{
		{"the week of the day", "FR", core.Petrol, "EUR", "2026-12-24", "2026-12-21", 1.9, ""},
		{"its Monday", "FR", core.Petrol, "EUR", "2026-12-21", "2026-12-21", 1.9, ""},
		{"its Sunday", "FR", core.Petrol, "EUR", "2026-12-27", "2026-12-21", 1.9, ""},
		{"the week before", "FR", core.Petrol, "EUR", "2026-12-20", "2026-12-14", 1.8, ""},
		{"diesel", "FR", core.Diesel, "EUR", "2026-12-24", "2026-12-21", 1.7, ""},
		{"diesel, a week without it", "FR", core.Diesel, "EUR", "2026-12-20", "", 0, core.GapPrice},
		{"in the currency, at the rate of the week", "SE", core.Petrol, "SEK", "2026-12-24", "2026-12-21", 16, ""},
		{"in another country's currency", "FR", core.Petrol, "SEK", "2026-12-20", "2026-12-14", 22.5, ""},
		{"a price not to be believed", "SE", core.Petrol, "EUR", "2026-12-20", "", 0, core.GapPrice},
		{"a week the bulletin skipped", "SE", core.Petrol, "EUR", "2026-12-06", "", 0, core.GapPrice},
		{"before the first week", "FR", core.Petrol, "EUR", "2026-11-01", "", 0, core.GapPrice},
		{"a week not out yet", "FR", core.Petrol, "EUR", "2026-12-28", "", 0, core.GapPending},
		{"not out yet, of a country outside the bulletin", "NO", core.Petrol, "EUR", "2026-12-28", "", 0, core.GapPrice},
		{"a currency outside the bulletin", "SE", core.Petrol, "NOK", "2026-12-24", "", 0, core.GapCurrency},
		{"a currency the week has no rate of", "SE", core.Petrol, "DKK", "2026-12-24", "", 0, core.GapPrice},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, gap := b.Average(tt.country, tt.kind, tt.currency, day(tt.at))
			if gap != tt.gap {
				t.Fatalf("%+v, %q, want %q", got, gap, tt.gap)
			}
			if gap == "" && (!got.Week.Equal(day(tt.week)) || math.Abs(got.PerLitre-tt.want) > 1e-9) {
				t.Errorf("%+v, want %v of the week of %s", got, tt.want, tt.week)
			}
		})
	}
	// Every currency offered is known in the bulletin's countries.
	for _, c := range core.FuelCurrencies() {
		if !slices.Contains(core.FuelCountries(), rateOf[c]) && c != "EUR" {
			t.Errorf("%s: no country gives its rate", c)
		}
	}
}

func TestReadRefusals(t *testing.T) {
	good := workbook(t, nil)
	for name, tt := range map[string]struct {
		status int
		body   []byte
		want   string
	}{
		"a status":               {http.StatusNotFound, good, "status 404"},
		"a page":                 {http.StatusOK, []byte("<html>"), "no workbook"},
		"another workbook":       {http.StatusOK, workbook(t, map[string]string{"xl/workbook.xml": strings.ReplaceAll(workbookXML, "Prices with taxes", "Prix")}), `no sheet "Prices with taxes"`},
		"a sheet nowhere":        {http.StatusOK, workbook(t, map[string]string{"xl/_rels/workbook.xml.rels": "<Relationships/>"}), "no sheet"},
		"a part missing":         {http.StatusOK, workbook(t, map[string]string{"xl/sharedStrings.xml": ""}), "sharedStrings.xml"},
		"a part cut":             {http.StatusOK, workbook(t, map[string]string{"xl/worksheets/sheet1.xml": sheetXML[:800]}), "sheet1.xml"},
		"columns of other names": {http.StatusOK, workbook(t, map[string]string{"xl/sharedStrings.xml": strings.ReplaceAll(stringsXML, "_price_with_tax", "")}), "no price"},
		"too large":              {http.StatusOK, make([]byte, maxBody+1), "larger"},
	} {
		t.Run(name, func(t *testing.T) {
			status, body := http.StatusOK, good
			b := server(t, func() (int, []byte) { return status, body })
			if err := b.read(context.Background()); err != nil {
				t.Fatal(err)
			}
			status, body = tt.status, tt.body
			if err := b.read(context.Background()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want %q", err, tt.want)
			}
			if _, gap := b.Average("FR", core.Petrol, "EUR", day("2026-12-24")); gap != "" {
				t.Error("the prices read before are lost")
			}
		})
	}
	b := server(t, nil)
	b.url = "http://127.0.0.1:1/bulletin"
	if err := b.read(context.Background()); err == nil {
		t.Error("no error without a server")
	}
	b.url = "://"
	if err := b.read(context.Background()); err == nil {
		t.Error("no error for no URL")
	}
}

// A sheet given by an absolute path in the workbook is found too.
func TestSheetAbsolutePath(t *testing.T) {
	rows, err := parse(workbook(t, map[string]string{"xl/_rels/workbook.xml.rels": strings.ReplaceAll(relsXML, `"worksheets/`, `"/xl/worksheets/`)}))
	if err != nil || len(rows) != 3 || !slices.IsSortedFunc(rows, func(a, b row) int { return a.week.Compare(b.week) }) {
		t.Errorf("%d rows, %v", len(rows), err)
	}
}

// Nothing is asked for until an account wants the prices; then again when the next week
// should be out, never within a day, and an hour after a failure.
func TestWhen(t *testing.T) {
	asked, status := 0, http.StatusInternalServerError
	b := server(t, func() (int, []byte) { asked++; return status, workbook(t, nil) })
	clk := clock.NewManual(day("2026-12-26"))
	b.clk, b.accounts = clk, wanted(false)
	step := func(name string, d time.Duration, want int) {
		t.Helper()
		clk.Advance(d)
		if b.once(context.Background()); asked != want {
			t.Errorf("%s: asked %d times, want %d", name, asked, want)
		}
	}
	step("no account", 0, 0)
	b.accounts = failing{}
	step("an account not known", 0, 0)
	b.accounts = wanted(true)
	step("within the hour of a failure", time.Minute, 0)
	step("wanted", time.Hour, 1)
	step("just after a refusal", time.Minute, 1)
	status = http.StatusOK
	step("an hour after it", time.Hour, 2)
	step("before the next Thursday", 4*24*time.Hour, 2)
	step("on the next Thursday", 24*time.Hour, 3) // the same weeks: the new one is late
	step("the same day", time.Hour, 3)
	step("the day after", 24*time.Hour, 4)
	b.accounts = wanted(false)
	step("no longer wanted", 7*24*time.Hour, 4)
}

type failing struct{}

func (failing) FuelPricesWanted(context.Context) (bool, error) { return false, io.ErrUnexpectedEOF }

func TestRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	asked := make(chan struct{}, 1)
	b := server(t, func() (int, []byte) {
		asked <- struct{}{}
		return http.StatusInternalServerError, nil
	})
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	<-asked
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run goes on after its context")
	}
}
