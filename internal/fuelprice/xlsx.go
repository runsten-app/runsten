package fuelprice

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The bulletin is an Excel workbook, read here for the little it takes: a sheet whose first
// row names the columns (SE_price_with_tax_euro95, in euros for 1,000 litres), and whose
// rows below hold a Monday in their first cell and the prices of that week.

const (
	sheetName = "Prices with taxes"
	// maxPart caps a part of the workbook once inflated: 9 MB in 2026.
	maxPart = 64 << 20
)

// The columns of a country, after its code.
const (
	petrolColumn = "_price_with_tax_euro95"
	dieselColumn = "_price_with_tax_diesel"
	rateColumn   = "_exchange_rate"
)

// What a value must lie within to be believed: euros for 1,000 litres, and euros for a unit
// of the currency.
const (
	minPrice, maxPrice = 200, 10_000
	minRate, maxRate   = 1e-4, 10
)

// epoch is the day 0 of a workbook's dates.
var epoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

// parse reads the weeks of the bulletin, oldest first. A value that is missing, or not to be
// believed, is left out; a file without any price is an error.
func parse(file []byte) ([]row, error) {
	z, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		return nil, fmt.Errorf("no workbook: %w", err)
	}
	sheet, err := sheetPath(z)
	if err != nil {
		return nil, err
	}
	var shared []string
	if err := elements(z, "xl/sharedStrings.xml", "si", func(si stringItem) error {
		shared = append(shared, si.text())
		return nil
	}); err != nil {
		return nil, err
	}
	var rows []row
	columns := map[string]string{} // their names, by letters
	if err := elements(z, sheet, "row", func(r sheetRow) error {
		if len(columns) == 0 {
			for _, c := range r.Cells {
				columns[c.column()] = c.text(shared)
			}
			return nil
		}
		if w, ok := weekOf(r, columns); ok {
			rows = append(rows, w)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errors.New("no price in the workbook")
	}
	slices.SortFunc(rows, func(a, b row) int { return a.week.Compare(b.week) })
	return rows, nil
}

// weekOf reads a row of prices; false for one without a date or a price.
func weekOf(r sheetRow, columns map[string]string) (row, bool) {
	w := row{petrol: map[string]float64{}, diesel: map[string]float64{}, rate: map[string]float64{}}
	for _, c := range r.Cells {
		v, ok := c.number()
		if !ok {
			continue
		}
		name := columns[c.column()]
		if c.column() == "A" && v == math.Trunc(v) && v > 0 && v < 1e5 {
			w.week = epoch.AddDate(0, 0, int(v))
		} else if country, ok := strings.CutSuffix(name, petrolColumn); ok && v >= minPrice && v <= maxPrice {
			w.petrol[country] = v / 1000
		} else if country, ok := strings.CutSuffix(name, dieselColumn); ok && v >= minPrice && v <= maxPrice {
			w.diesel[country] = v / 1000
		} else if country, ok := strings.CutSuffix(name, rateColumn); ok && v >= minRate && v <= maxRate {
			w.rate[country] = v
		}
	}
	return w, !w.week.IsZero() && len(w.petrol)+len(w.diesel) > 0
}

// stringItem is an entry of the workbook's shared strings, in one piece or in runs.
type stringItem struct {
	T    string   `xml:"t"`
	Runs []string `xml:"r>t"`
}

func (s stringItem) text() string { return s.T + strings.Join(s.Runs, "") }

type sheetRow struct {
	Cells []cell `xml:"c"`
}

type cell struct {
	Ref   string `xml:"r,attr"`
	Type  string `xml:"t,attr"`
	Value string `xml:"v"`
}

// column is the letters of the cell's reference: AB of AB12.
func (c cell) column() string { return strings.TrimRight(c.Ref, "0123456789") }

func (c cell) text(shared []string) string {
	if c.Type != "s" {
		return c.Value
	}
	if i, err := strconv.Atoi(c.Value); err == nil && i >= 0 && i < len(shared) {
		return shared[i]
	}
	return ""
}

func (c cell) number() (float64, bool) {
	if c.Type != "" && c.Type != "n" {
		return 0, false
	}
	v, err := strconv.ParseFloat(c.Value, 64)
	return v, err == nil
}

// sheetPath finds the part that holds the sheet of the prices.
func sheetPath(z *zip.Reader) (string, error) {
	id := ""
	if err := elements(z, "xl/workbook.xml", "sheet", func(s struct {
		Name string `xml:"name,attr"`
		ID   string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
	},
	) error {
		if s.Name == sheetName {
			id = s.ID
		}
		return nil
	}); err != nil {
		return "", err
	}
	target := ""
	if err := elements(z, "xl/_rels/workbook.xml.rels", "Relationship", func(r struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
	},
	) error {
		if r.ID == id {
			target = r.Target
		}
		return nil
	}); err != nil {
		return "", err
	}
	if id == "" || target == "" {
		return "", fmt.Errorf("no sheet %q in the workbook", sheetName)
	}
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(target, "/"), nil
	}
	return path.Join("xl", target), nil
}

// elements decodes each element of a name in a part of the workbook, one at a time.
func elements[T any](z *zip.Reader, part, name string, f func(T) error) error {
	r, err := z.Open(part)
	if err != nil {
		return fmt.Errorf("workbook: %w", err)
	}
	defer func() { _ = r.Close() }()
	d := xml.NewDecoder(io.LimitReader(r, maxPart))
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("workbook, %s: %w", part, err)
		}
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == name {
			var v T
			if err := d.DecodeElement(&v, &e); err != nil {
				return fmt.Errorf("workbook, %s: %w", part, err)
			}
			if err := f(v); err != nil {
				return err
			}
		}
	}
}
