package vwdataact

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// testdata/export.json is made up, written as the portal writes a one-time export: the
// records in no order, each session's and each curve's stamped in January 1970 (their
// end in seconds, taken for milliseconds), the indices from 1, a session the backend
// filled in part, the car's state beside, records without a value or without a time.

func fixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/export.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func zipped(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func read(data []byte) (Export, error) {
	return Read(context.Background(), bytes.NewReader(data), int64(len(data)))
}

func readWithinLimit(data []byte, limit int64) (Export, error) {
	return readWithin(context.Background(), bytes.NewReader(data), int64(len(data)), limit)
}

func at(s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return v
}

func val(v *float64) string {
	if v == nil {
		return "none"
	}
	return fmt.Sprint(*v)
}

func TestRead(t *testing.T) {
	data := fixture(t)
	for name, upload := range map[string][]byte{
		"the JSON file": data,
		"the ZIP": zipped(t, map[string][]byte{
			"WAUZZZGF0TA000001_20260312054425.json": data,
			"__MACOSX/._WAUZZZGF0TA000001.json":     []byte("resource fork"),
			"readme.txt":                            []byte("not read"),
		}),
		"with a byte order mark": append([]byte("\xef\xbb\xbf"), data...),
	} {
		t.Run(name, func(t *testing.T) {
			exp, err := read(upload)
			if err != nil {
				t.Fatal(err)
			}
			if exp.VIN != "WAUZZZGF0TA000001" || exp.Records != 87 || len(exp.Sessions) != 3 {
				t.Fatalf("VIN %q, %d records, %d sessions", exp.VIN, exp.Records, len(exp.Sessions))
			}
			ac, dc, partial := exp.Sessions[0], exp.Sessions[1], exp.Sessions[2]
			if ac.ID != "0b6f2c1e-5a43-4d8e-9c77-21f0a4e5b301" || ac.Type != "AC" ||
				!ac.Connected.Equal(at("2026-03-02T17:42:10Z")) || !ac.Start.Equal(at("2026-03-02T17:43:05Z")) ||
				!ac.Stop.Equal(at("2026-03-02T21:58:40Z")) || !ac.Unplugged.Equal(at("2026-03-03T06:12:31Z")) ||
				val(ac.StartSoC) != "41" || val(ac.EndSoC) != "80" || val(ac.DeltaSoC) != "39" ||
				val(ac.EnergyKWh) != "32.5" || val(ac.AveragePowerKW) != "7.6" || val(ac.PeakPowerKW) != "11" ||
				val(ac.CurveEnergyKWh) != "32.5" {
				t.Errorf("AC session: %+v", ac)
			}
			if dc.Type != "DC" || val(dc.EnergyKWh) != "50.5" || val(dc.PeakPowerKW) != "183.4" || dc.CurveEnergyKWh != nil {
				t.Errorf("DC session: %+v", dc)
			}
			// What the backend left out is absent, never zero.
			if partial.ID != "e2c85d37-91ab-4f60-b3d4-5a7e06c9d803" || !partial.Connected.IsZero() || !partial.Unplugged.IsZero() ||
				partial.StartSoC != nil || partial.EnergyKWh != nil || partial.AveragePowerKW != nil ||
				val(partial.EndSoC) != "60" || val(partial.DeltaSoC) != "29" || val(partial.CurveEnergyKWh) != "14" ||
				!partial.Start.Equal(at("2026-03-09T20:59:31Z")) {
				t.Errorf("partial session: %+v", partial)
			}
		})
	}
}

func TestReadJoinsCurvesBySession(t *testing.T) {
	rec := func(name, value string) string {
		return fmt.Sprintf(`{"dataFieldName":%q,"value":%q,"timestampUtc":"1970-01-21T16:54:40.551Z"}`, name, value)
	}
	doc := `{"Data":[` + strings.Join([]string{
		rec("chargingSession.[4].sessionId", "b"), rec("chargingSession.[2].sessionId", "a"),
		// The curves are numbered otherwise than their sessions.
		rec("powerCurve.[1].sessionId", "b"), rec("powerCurve.[1].timeCurve.[1].deltaChargeEnergy", "2.5"),
		rec("powerCurve.[1].timeCurve.[2].deltaChargeEnergy", "0.5 kWh"),
		rec("powerCurve.[1].timeCurve.[3].deltaChargeEnergy", "-1"), rec("powerCurve.[1].timeCurve.[4].deltaChargeEnergy", "NaN"),
		// A curve of no session, one without a point, names that are not the portal's.
		rec("powerCurve.[7].timeCurve.[1].deltaChargeEnergy", "9"), rec("powerCurve.[8].sessionId", "a"),
		rec("chargingSession.[x].sessionId", "c"), rec("chargingSession.[-1].sessionId", "c"), rec("chargingSession.[3]", "c"),
		rec("powerCurve.[y].sessionId", "c"), rec("chargingSession.[2].startChargingTimestamp", "yesterday"),
		rec("chargingSession.[2].stopChargingTimestamp", "2026-03-02 21:58:40"), rec("chargingSession.[2].startSoc", "high"),
		`{"dataFieldName":"chargingSession.[2].endSoc"}`, `{"dataFieldName":"chargingSession.[2].deltaSoc","value":12}`,
		`{"dataFieldName":null,"value":"x"}`, `{"dataFieldName":7,"value":"x"}`,
	}, ",") + `],"vin":null,"userId":{"id":1},"extra":[1,2]}`
	exp, err := read([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if exp.VIN != "" || exp.Records != 20 || len(exp.Sessions) != 2 {
		t.Fatalf("%+v", exp)
	}
	a, b := exp.Sessions[0], exp.Sessions[1]
	if a.ID != "a" || a.CurveEnergyKWh != nil || !a.Start.IsZero() || !a.Stop.Equal(at("2026-03-02T21:58:40Z")) ||
		a.StartSoC != nil || a.EndSoC != nil || a.DeltaSoC != nil {
		t.Errorf("a: %+v", a)
	}
	if b.ID != "b" || val(b.CurveEnergyKWh) != "3" {
		t.Errorf("b: %+v", b)
	}
}

func TestReadWithoutSessions(t *testing.T) {
	exp, err := read([]byte(`{"vin":" WVWZZZ ","userId":"u","Data":[{"dataFieldName":"mileage_km","value":"59570 km"}]}`))
	if err != nil || exp.VIN != "WVWZZZ" || exp.Records != 1 || len(exp.Sessions) != 0 {
		t.Errorf("%+v, %v", exp, err)
	}
}

func TestReadRefuses(t *testing.T) {
	many := map[string][]byte{}
	for i := range maxMembers + 1 {
		many[fmt.Sprintf("%d.json", i)] = []byte(`{"Data":[]}`)
	}
	var sessions strings.Builder
	sessions.WriteString(`{"Data":[`)
	for i := range maxSessions + 1 {
		if i > 0 {
			sessions.WriteByte(',')
		}
		fmt.Fprintf(&sessions, `{"dataFieldName":"chargingSession.[%d].sessionId","value":"s"}`, i)
	}
	sessions.WriteString(`]}`)
	curves := strings.ReplaceAll(sessions.String(), "chargingSession", "powerCurve")
	for name, tc := range map[string]struct {
		upload []byte
		reason string
	}{
		"a text file":            {[]byte("Start time;End time\n"), "neither a ZIP nor the export's JSON file"},
		"an empty file":          {nil, "neither a ZIP nor the export's JSON file"},
		"a JSON list":            {[]byte(`[{"dataFieldName":"x"}]`), "neither a ZIP nor the export's JSON file"},
		"no Data":                {[]byte(`{"vin":"X","userId":"u"}`), "the JSON file has no Data"},
		"Data that is no list":   {[]byte(`{"Data":{"a":1}}`), "its Data is not a list of records"},
		"a record that is none":  {[]byte(`{"Data":["x"]}`), "a record is unreadable"},
		"cut short":              {[]byte(`{"Data":[{"dataFieldName":"x","value":"1"}`), "a record is unreadable"},
		"cut short at its end":   {[]byte(`{"Data":[]`), "cut short or corrupt"},
		"cut short after Data":   {[]byte(`{"Data":[{"dataFieldName":"x","value":"1"}]`), "cut short or corrupt"},
		"content after its end":  {[]byte(`{"Data":[]}{"Data":[]}`), "content after its end"},
		"cut short in the VIN":   {[]byte(`{"vin":`), "cut short or corrupt"},
		"cut short elsewhere":    {[]byte(`{"userId":`), "cut short or corrupt"},
		"cut short in a key":     {[]byte(`{"vin":"X",`), "cut short or corrupt"},
		"a ZIP without the JSON": {zipped(t, map[string][]byte{"data.csv": []byte("a;b\n")}), "no JSON file in the ZIP"},
		"a ZIP cut short":        {zipped(t, map[string][]byte{"a.json": []byte(`{"Data":[]}`)})[:40], "the ZIP is unreadable"},
		"the exports of two cars": {
			zipped(t, map[string][]byte{"a.json": []byte(`{"vin":"A","Data":[]}`), "b.json": []byte(`{"vin":"B","Data":[]}`)}),
			"the ZIP holds the exports of several cars",
		},
		"too many files":    {zipped(t, many), "more than 100 files in the ZIP"},
		"too many sessions": {[]byte(sessions.String()), "more than 100000 charging sessions"},
		"too many curves":   {[]byte(curves), "more than 100000 power curves"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := read(tc.upload)
			var fe *FormatError
			if !errors.As(err, &fe) || !strings.Contains(fe.Reason, tc.reason) {
				t.Errorf("%v, want %q", err, tc.reason)
			}
			if err != nil && !strings.HasPrefix(err.Error(), "not an export of the Volkswagen group's EU Data Act portal: ") {
				t.Errorf("%v", err)
			}
		})
	}
}

func TestReadBoundsWhatItInflates(t *testing.T) {
	data := fixture(t)
	for name, upload := range map[string][]byte{
		"the JSON file": data,
		"the ZIP":       zipped(t, map[string][]byte{"a.json": data}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readWithinLimit(upload, int64(len(data))-1)
			var fe *FormatError
			if !errors.As(err, &fe) || !strings.Contains(fe.Reason, "once unzipped") {
				t.Errorf("%v", err)
			}
		})
	}
	// Two files that fit one by one, not together.
	_, err := readWithinLimit(zipped(t, map[string][]byte{"a.json": data, "b.json": data}), int64(len(data))+10)
	var fe *FormatError
	if !errors.As(err, &fe) || !strings.Contains(fe.Reason, "once unzipped") {
		t.Errorf("two files: %v", err)
	}
	if _, err := readWithinLimit(data, int64(len(data))); err != nil {
		t.Errorf("an export of the bound's size: %v", err)
	}
}

type failing struct{}

func (failing) ReadAt([]byte, int64) (int, error) { return 0, errors.New("disk") }

func TestReadFailure(t *testing.T) {
	_, err := Read(context.Background(), failing{}, 10)
	var fe *FormatError
	if err == nil || errors.As(err, &fe) {
		t.Errorf("%v", err)
	}
}

func TestInstant(t *testing.T) {
	for value, want := range map[string]string{
		"2026-09-08T13:23:14Z":      "2026-09-08T13:23:14Z",
		"2026-09-08T13:23:14.217Z":  "2026-09-08T13:23:14.217Z",
		"2026-09-09T17:10:46+02:00": "2026-09-09T15:10:46Z",
		"2026-09-08T00:00Z":         "2026-09-08T00:00:00Z",
		"2026-09-17 18:19:01":       "2026-09-17T18:19:01Z",
		"2026-09-10T10:26:00":       "2026-09-10T10:26:00Z",
		"2026-09-10T10:26:00.5":     "2026-09-10T10:26:00.5Z",
	} {
		if got := instant(value); !got.Equal(at(want)) || got.Location() != time.UTC {
			t.Errorf("%q: %v", value, got)
		}
	}
	for _, value := range []string{"", "N/A", "1789742208703", "+58665-02-15T11:43:07Z"} {
		if got := instant(value); !got.IsZero() {
			t.Errorf("%q: %v", value, got)
		}
	}
}

func TestNumber(t *testing.T) {
	for value, want := range map[string]string{
		"41": "41", "4.800000190734863": "4.800000190734863", "59570 km": "59570", "0.0": "0", "-3": "-3",
		"": "none", "invalid": "none", "NaN": "none", "+Inf": "none", "km 12": "none",
	} {
		if got := val(number(value)); got != want {
			t.Errorf("%q: %s, want %s", value, got, want)
		}
	}
}

func TestReadStopsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, data := range map[string][]byte{
		"the JSON file": fixture(t),
		"the ZIP":       zipped(t, map[string][]byte{"a.json": fixture(t)}),
	} {
		_, err := Read(ctx, bytes.NewReader(data), int64(len(data)))
		var fe *FormatError
		if !errors.Is(err, context.Canceled) || errors.As(err, &fe) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
