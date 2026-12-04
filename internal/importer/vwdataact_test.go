package importer

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"runsten/internal/core"
	"runsten/internal/platform/clock"
	"runsten/internal/vwdataact"
)

func TestConvertVWSession(t *testing.T) {
	start := time.Date(2026, 3, 2, 17, 43, 5, 0, time.UTC)
	stop := start.Add(4 * time.Hour)
	f := func(v float64) *float64 { return &v }
	valid := func() vwdataact.Session {
		return vwdataact.Session{
			ID: "0b6f2c1e-5a43-4d8e-9c77-21f0a4e5b301", Connected: start.Add(-time.Minute), Start: start, Stop: stop,
			Unplugged: stop.Add(8 * time.Hour), StartSoC: f(41), EndSoC: f(80), DeltaSoC: f(39), EnergyKWh: f(32.5),
			AveragePowerKW: f(7.6), PeakPowerKW: f(11), Type: "AC", CurveEnergyKWh: f(32),
		}
	}
	// The charging's times, not the plug's; the session's energy before its curve's.
	c, ok := convertVWSession(valid(), t0)
	if !ok || c.Start != exact(start) || c.End != exact(stop) || c.DetectedAt != t0 ||
		c.Import.V != (core.Import{Source: SourceVWDataAct, SourceID: "0b6f2c1e-5a43-4d8e-9c77-21f0a4e5b301", ImportedAt: t0}) ||
		c.Sources[0] != SourceVWDataAct || c.StartSoC.V != 41 || c.EndSoC.V != 80 || c.EnergyPowerKWh.V != 32.5 ||
		c.AveragePowerKW.V != 7.6 || c.Type.V != core.AC || c.Position.OK || c.EnergyMeasuredKWh.OK || c.EnergySoCKWh.OK ||
		c.Capacity.OK {
		t.Errorf("%+v", c)
	}

	for name, tc := range map[string]struct {
		change func(*vwdataact.Session)
		check  func(core.Charge) bool
	}{
		"a fast charge":   {func(s *vwdataact.Session) { s.Type = "dc" }, func(c core.Charge) bool { return c.Type.V == core.DC }},
		"an unknown type": {func(s *vwdataact.Session) { s.Type = "invalid" }, func(c core.Charge) bool { return !c.Type.OK }},
		"no starting level: the final one less the gain": {
			func(s *vwdataact.Session) { s.StartSoC = nil },
			func(c core.Charge) bool { return c.StartSoC.OK && c.StartSoC.V == 41 },
		},
		"neither starting level nor gain": {
			func(s *vwdataact.Session) { s.StartSoC, s.DeltaSoC = nil, nil },
			func(c core.Charge) bool { return !c.StartSoC.OK && c.EndSoC.V == 80 },
		},
		"no energy: the curve's": {
			func(s *vwdataact.Session) { s.EnergyKWh = nil },
			func(c core.Charge) bool { return c.EnergyPowerKWh.V == 32 },
		},
		"no average power: the energy over the charging": {
			func(s *vwdataact.Session) { s.AveragePowerKW = nil },
			func(c core.Charge) bool { return c.AveragePowerKW.V == 32.5/4 },
		},
		"a session of no length": {
			func(s *vwdataact.Session) { s.AveragePowerKW, s.Stop = nil, s.Start },
			func(c core.Charge) bool { return !c.AveragePowerKW.OK },
		},
		"neither energy nor curve": {
			func(s *vwdataact.Session) { s.EnergyKWh, s.CurveEnergyKWh, s.AveragePowerKW = nil, nil, nil },
			func(c core.Charge) bool { return !c.EnergyPowerKWh.OK && !c.AveragePowerKW.OK },
		},
		"an identifier the store would refuse: the start": {
			func(s *vwdataact.Session) { s.ID = "a session/1" },
			func(c core.Charge) bool { return c.Import.V.SourceID == "1772473385000" },
		},
		"no identifier: the start": {
			func(s *vwdataact.Session) { s.ID = "" },
			func(c core.Charge) bool { return c.Import.V.SourceID == "1772473385000" },
		},
	} {
		s := valid()
		tc.change(&s)
		if c, ok := convertVWSession(s, t0); !ok || !tc.check(c) {
			t.Errorf("%s: %+v, %v", name, c, ok)
		}
	}

	for name, change := range map[string]func(*vwdataact.Session){
		"no start":               func(s *vwdataact.Session) { s.Start = time.Time{} },
		"no stop":                func(s *vwdataact.Session) { s.Stop = time.Time{} },
		"stops before it starts": func(s *vwdataact.Session) { s.Stop = start.Add(-time.Second) },
		"a level above 100":      func(s *vwdataact.Session) { s.EndSoC = f(101) },
		"a starting level below 0": func(s *vwdataact.Session) {
			s.StartSoC, s.EndSoC, s.DeltaSoC = nil, f(10), f(20)
		},
		"a negative energy": func(s *vwdataact.Session) { s.EnergyKWh = f(-1) },
		"a negative power":  func(s *vwdataact.Session) { s.AveragePowerKW = f(-1) },
	} {
		s := valid()
		change(&s)
		if c, ok := convertVWSession(s, t0); ok {
			t.Errorf("%s: %+v", name, c)
		}
	}
}

// chargeSaver is a store that takes charges alone.
type chargeSaver struct {
	charges []core.Charge
	err     error
}

func (s *chargeSaver) SaveImport(_ context.Context, accountID, vehicleID string, trips []ImportedTrip, charges []core.Charge) (Result, error) {
	if s.err != nil {
		return Result{}, s.err
	}
	if accountID != "acc" || vehicleID != "veh" || trips != nil {
		return Result{}, errors.New("unexpected call")
	}
	s.charges = charges
	return Result{Saved: len(charges), Cutoff: cutoff}, nil
}

func vwExport(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../vwdataact/testdata/export.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestFilesVWDataAct(t *testing.T) {
	data := vwExport(t)
	store := &chargeSaver{}
	files := NewFiles(store, clock.NewManual(t0))
	rep, err := files.VWDataAct(context.Background(), "acc", "veh", "wauzzzgf0ta000001", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Saved != 3 || rep.Invalid != 0 || !rep.Cutoff.Equal(cutoff) || len(store.charges) != 3 {
		t.Fatalf("%+v, %d charges", rep, len(store.charges))
	}
	ac, dc, partial := store.charges[0], store.charges[1], store.charges[2]
	if ac.EnergyPowerKWh.V != 32.5 || ac.Type.V != core.AC || dc.Type.V != core.DC || dc.EnergyPowerKWh.V != 50.5 ||
		dc.Start.After != time.Date(2026, 3, 7, 10, 16, 2, 0, time.UTC) {
		t.Errorf("%+v\n%+v", ac, dc)
	}
	// The session filled in part: its level from the gain, its energy from its curve, its
	// average power from both.
	if partial.StartSoC.V != 31 || partial.EndSoC.V != 60 || partial.EnergyPowerKWh.V != 14 ||
		math.Abs(partial.AveragePowerKW.V-2.236) > 0.001 {
		t.Errorf("%+v", partial)
	}
}

func TestFilesVWDataActLeavesOut(t *testing.T) {
	rec := func(i int, field, value string) string {
		return `{"dataFieldName":"chargingSession.[` + strconv.Itoa(i) + `].` + field + `","value":"` + value + `"}`
	}
	session := func(i int, id, start, stop, startSoC, endSoC, energy string) string {
		return strings.Join([]string{
			rec(i, "sessionId", id), rec(i, "startChargingTimestamp", start), rec(i, "stopChargingTimestamp", stop),
			rec(i, "startSoc", startSoC), rec(i, "endSoc", endSoC), rec(i, "totalEnergyCharged", energy),
		}, ",")
	}
	// A masked VIN tells no car apart. Of the sessions: one that charged, the same again
	// at another index, one that added nothing, one whose level stayed while its energy
	// did not, and one without its end.
	doc := `{"vin":"***000001","Data":[` + strings.Join([]string{
		session(1, "a", "2026-03-02T17:43:05Z", "2026-03-02T21:58:40Z", "41", "80", "32.5"),
		session(2, "a", "2026-03-02T17:43:05Z", "2026-03-02T21:58:40Z", "41", "80", "32.5"),
		session(3, "b", "2026-03-03T17:00:00Z", "2026-03-03T17:00:20Z", "80", "80", "0.0"),
		session(4, "c", "2026-03-04T17:00:00Z", "2026-03-04T17:10:00Z", "83", "83", "0.5"),
		session(5, "d", "2026-03-05T17:00:00Z", "", "20", "30", "5.0"),
	}, ",") + `]}`
	store := &chargeSaver{}
	rep, err := NewFiles(store, clock.NewManual(t0)).VWDataAct(context.Background(), "acc", "veh", "WAUZZZGF0TA000001",
		strings.NewReader(doc), int64(len(doc)))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Saved != 2 || rep.Invalid != 1 || store.charges[0].Import.V.SourceID != "a" || store.charges[1].Import.V.SourceID != "c" {
		t.Errorf("%+v, %+v", rep, store.charges)
	}
}

func TestFilesVWDataActRefuses(t *testing.T) {
	data := vwExport(t)
	run := func(store *chargeSaver, vin string, upload []byte) error {
		_, err := NewFiles(store, clock.NewManual(t0)).VWDataAct(context.Background(), "acc", "veh", vin,
			bytes.NewReader(upload), int64(len(upload)))
		return err
	}
	var fe *vwdataact.FormatError
	if err := run(&chargeSaver{}, "WAUZZZGF0TA000001", []byte("a;b\n")); !errors.As(err, &fe) {
		t.Errorf("not the export: %v", err)
	}
	var other *OtherCarError
	store := &chargeSaver{}
	if err := run(store, "WAUZZZGF0TA000002", data); !errors.As(err, &other) || other.VIN != "WAUZZZGF0TA000001" ||
		err.Error() != "the export is the one of WAUZZZGF0TA000001" || store.charges != nil {
		t.Errorf("another car's: %v", err)
	}
	// A vehicle whose VIN is unknown takes the export as it is.
	if err := run(&chargeSaver{}, "", data); err != nil {
		t.Errorf("no VIN: %v", err)
	}
	var none *NoHistoryError
	empty := []byte(`{"vin":"WAUZZZGF0TA000001","Data":[{"dataFieldName":"mileage_info.value","value":"4127"}]}`)
	if err := run(&chargeSaver{}, "WAUZZZGF0TA000001", empty); !errors.As(err, &none) || none.Records != 1 ||
		!strings.Contains(err.Error(), "holds no charging session (1 records)") {
		t.Errorf("no session: %v", err)
	}
	failure := errors.New("database down")
	if err := run(&chargeSaver{err: failure}, "WAUZZZGF0TA000001", data); !errors.Is(err, failure) {
		t.Errorf("a store that fails: %v", err)
	}
}
