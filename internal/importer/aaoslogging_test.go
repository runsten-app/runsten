package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"runsten/internal/aaoslogging"
	"runsten/internal/core"
	"runsten/internal/platform/clock"
)

func TestConvertAAOSTrip(t *testing.T) {
	start := time.Date(2026, 10, 4, 7, 40, 0, 0, time.FixedZone("CEST", 2*3600))
	end := start.Add(10 * time.Minute)
	f := func(v float64) *float64 { return &v }
	valid := func() aaoslogging.Trip {
		return aaoslogging.Trip{
			ID: "dataset-a-2", Start: start, End: &end, DistanceKm: f(8.4), EnergyKWh: f(1.35), EnergySource: "vehicle_sensor",
			StartLat: f(57.7), StartLon: f(11.97), EndLat: f(57.72), EndLon: f(12),
			Telemetry: []aaoslogging.Sample{
				{At: start.Add(5 * time.Minute), BatteryPercent: f(79), RangeKm: f(300), OutsideTempC: f(8)},
				{At: start, RangeKm: f(310), OutsideTempC: f(7)},
				{At: start.Add(time.Second), BatteryPercent: f(80), RangeKm: f(309), OutsideTempC: f(9)},
				{At: end, BatteryPercent: f(101), RangeKm: f(296), OutsideTempC: f(-300)},
			},
			Route: []aaoslogging.Point{
				{At: end, Lat: 57.72, Lon: 12}, {At: start, Lat: 57.7, Lon: 11.97}, {At: start.Add(time.Minute), Lat: 57.71, Lon: 11.99},
			},
		}
	}
	it, ok := convertAAOSTrip(valid(), t0)
	trip := it.Trip
	if !ok || trip.Start.After != start.UTC() || trip.End.Before != end.UTC() || trip.DetectedAt != t0 ||
		trip.Import.V.Source != SourceAAOSLogging || trip.Import.V.SourceID != "dataset-a-2" ||
		trip.Sources[0] != SourceAAOSLogging || trip.DistanceKm.V != 8.4 || trip.EnergyKWh.V != 1.35 ||
		trip.From.V != (core.Position{Lat: 57.7, Lon: 11.97}) || trip.To.V != (core.Position{Lat: 57.72, Lon: 12}) ||
		trip.StartOdometerKm.OK || trip.Capacity.OK {
		t.Errorf("%+v", trip)
	}
	// The samples sorted; 101 % and -300 °C are no values.
	if trip.StartSoC.V != 80 || trip.EndSoC.V != 79 || trip.StartRangeKm.V != 310 || trip.EndRangeKm.V != 296 ||
		trip.OutsideTempC.V != 8 {
		t.Errorf("SoC %v→%v, range %v→%v, %v °C", trip.StartSoC, trip.EndSoC, trip.StartRangeKm, trip.EndRangeKm, trip.OutsideTempC)
	}
	if want := `{"type":"LineString","coordinates":[[11.97,57.7],[11.99,57.71],[12,57.72]]}`; string(it.Track) != want {
		t.Errorf("track %s", it.Track)
	}

	noEnds := valid()
	noEnds.StartLat, noEnds.StartLon, noEnds.EndLat, noEnds.EndLon = nil, nil, nil, nil
	if it, ok := convertAAOSTrip(noEnds, t0); !ok || it.Trip.From.V != (core.Position{Lat: 57.7, Lon: 11.97}) ||
		it.Trip.To.V != (core.Position{Lat: 57.72, Lon: 12}) {
		t.Errorf("the ends from the route: %+v %+v", it.Trip.From, it.Trip.To)
	}
	for _, class := range []string{"HYBRID", "FUEL", "UNKNOWN"} {
		hybrid := valid()
		hybrid.VehicleType = class
		// Its range is fuel's too, its battery's energy not all it used: neither is kept.
		if it, ok := convertAAOSTrip(hybrid, t0); !ok || it.Trip.EnergyKWh.OK || it.Trip.StartRangeKm.OK ||
			it.Trip.EndRangeKm.OK || it.Trip.StartSoC.V != 80 || it.Trip.DistanceKm.V != 8.4 {
			t.Errorf("%s: %+v", class, it.Trip)
		}
	}
	electric := valid()
	electric.VehicleType = "ELECTRIC"
	if it, ok := convertAAOSTrip(electric, t0); !ok || it.Trip.EnergyKWh.V != 1.35 || it.Trip.StartRangeKm.V != 310 {
		t.Errorf("ELECTRIC: %+v", it.Trip)
	}
	bare := aaoslogging.Trip{ID: "x", Start: start, End: &end}
	if it, ok := convertAAOSTrip(bare, t0); !ok || it.Track != nil || it.Trip.From.OK || it.Trip.StartSoC.OK ||
		it.Trip.EnergyKWh.OK || it.Trip.OutsideTempC.OK {
		t.Errorf("without values: %+v", it)
	}
	for name, change := range map[string]func(*aaoslogging.Trip){
		"gained":         func(t *aaoslogging.Trip) { t.EnergyKWh = f(-0.2) },
		"unknown source": func(t *aaoslogging.Trip) { t.EnergySource = "unknown" },
		"no source":      func(t *aaoslogging.Trip) { t.EnergySource = "" },
	} {
		tr := valid()
		change(&tr)
		if it, ok := convertAAOSTrip(tr, t0); !ok || it.Trip.EnergyKWh.OK {
			t.Errorf("%s: %+v", name, it.Trip.EnergyKWh)
		}
	}
	for name, change := range map[string]func(*aaoslogging.Trip){
		"unfinished":  func(t *aaoslogging.Trip) { t.End = nil },
		"ends before": func(t *aaoslogging.Trip) { before := start.Add(-time.Second); t.End = &before },
		"a latitude":  func(t *aaoslogging.Trip) { t.StartLat = f(91) },
		"a distance":  func(t *aaoslogging.Trip) { t.DistanceKm = f(-1) },
	} {
		tr := valid()
		change(&tr)
		if _, ok := convertAAOSTrip(tr, t0); ok {
			t.Errorf("%s: converted", name)
		}
	}
	if id := aaosSourceID("trip/2026:10"); len(id) != 64 || id != aaosSourceID("trip/2026:10") || !sourceIDPattern.MatchString(id) {
		t.Errorf("an ID the store refuses: %q", id)
	}
}

func TestFilesAAOSLogging(t *testing.T) {
	export, err := os.ReadFile("../aaoslogging/testdata/export.zip")
	if err != nil {
		t.Fatal(err)
	}
	s := &saver{}
	files := NewFiles(s, clock.NewManual(t0))
	full := []aaoslogging.File{{Name: "export.zip", R: bytes.NewReader(export), Size: int64(len(export))}}
	// Three trips, one unfinished: two saved, of which the saver skips one.
	rep, err := files.AAOSLogging(context.Background(), "acc", "veh", full)
	if err != nil || rep.Saved != 1 || rep.Skipped != 1 || rep.Invalid != 1 || rep.Cutoff != cutoff || len(s.trips) != 2 {
		t.Fatalf("%+v, %v", rep, err)
	}
	if s.trips[0].Trip.Import.V.SourceID != "dataset-a-1" || s.trips[1].Track == nil || !s.trips[1].Trip.StartSoC.OK {
		t.Errorf("%+v", s.trips)
	}
	// Sending the same archives without the manifest must preserve the store's
	// keys and the tracks used to complete matching trips.
	want := s.trips
	for i := range want {
		if want[i].Selected {
			t.Fatal("full export marked as a selection")
		}
		want[i].Selected = true
	}
	s.trips = nil
	z, err := zip.NewReader(bytes.NewReader(export), int64(len(export)))
	if err != nil {
		t.Fatal(err)
	}
	var selected []aaoslogging.File
	for _, member := range z.File {
		if path.Ext(member.Name) != ".zip" {
			continue
		}
		r, err := member.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		selected = append(selected, aaoslogging.File{Name: path.Base(member.Name), R: bytes.NewReader(data), Size: int64(len(data))})
	}
	if _, err := files.AAOSLogging(context.Background(), "acc", "veh", selected); err != nil || !reflect.DeepEqual(s.trips, want) {
		t.Fatalf("selected archives differ from full import: %v", err)
	}
	s.trips = nil
	var fe *aaoslogging.FormatError
	selected = append(selected, aaoslogging.File{Name: "day-2026-10-05-bad.zip", R: strings.NewReader("trips"), Size: 5})
	if _, err := files.AAOSLogging(context.Background(), "acc", "veh", selected); !errors.As(err, &fe) || s.trips != nil {
		t.Errorf("broken last archive: %v, saved %d trips", err, len(s.trips))
	}
	boom := errors.New("boom")
	s.err = boom
	if _, err := files.AAOSLogging(context.Background(), "acc", "veh", full); !errors.Is(err, boom) {
		t.Errorf("the store failing: %v", err)
	}
}
