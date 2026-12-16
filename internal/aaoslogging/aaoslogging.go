// Package aaoslogging reads the export of AAOS Logging, an Android Automotive app that
// records a car's trips and syncs them to its user's Google Drive: the ZIP Google Drive
// gives for the car's folder (AAOSLogging/<car>_<id>), for its Sync or V3 folder, or for
// the Commits and Artifacts folders of V3 chosen together. It also reads selected daily
// and monthly archives. Trips are returned in the app's units.
//
// The format is the app's Drive sync V3, documented by its developer's Home Assistant
// integration (github.com/devmcage/aaos-drive, docs/ATTRIBUTES.md): V3/Commits holds the
// generations' manifests, commit-<20-digit sequence>-<generationId>.json, the newest the
// current one; it lists the files of V3/Artifacts with their size and SHA-256, among them
// the day and month archives, ZIPs of YYYY-MM-DD.json day files. For a full export,
// only the newest generation is read. Each trip archive is checked against its
// manifest so a partial sync cannot silently drop trips. The
// car's Backup folder, the app's copies of earlier Sync folders, is not read.
package aaoslogging

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Trip is a trip of the export. Its times are the app's, to the millisecond.
type Trip struct {
	ID    string // the app's tripId, stable across generations
	Start time.Time
	End   *time.Time // nil while the trip is unfinished
	// DistanceKm is the app's, from the odometer, the GPS or the speed: not an odometer.
	DistanceKm *float64
	// EnergyKWh is the net energy over the trip, regeneration included: negative when
	// it gained. EnergySource tells where it comes from: vehicle_sensor, the car's
	// power readings, is traction energy only (Android Automotive exposes neither
	// climate, battery conditioning nor the auxiliaries), less than what the battery
	// lost; derived_battery_energy, from the battery's remaining energy, is an
	// estimate of what it lost, auxiliaries included; mixed_vehicle_sensor_and_derived
	// is both; unknown (or empty) is neither.
	EnergyKWh    *float64
	EnergySource string
	// VehicleType is the app's class of the car on this trip: ELECTRIC, HYBRID, FUEL
	// or UNKNOWN; empty in the exports before it.
	VehicleType        string
	StartLat, StartLon *float64 // decimal degrees
	EndLat, EndLon     *float64
	Telemetry          []Sample // as recorded, not sorted
	Route              []Point  // as recorded, not sorted
}

// Sample is a telemetry sample of a trip: only the values Runsten reads of its 79.
type Sample struct {
	At             time.Time
	BatteryPercent *float64 // %, of the usable capacity
	RangeKm        *float64 // the range the car estimates
	OutsideTempC   *float64 // the car's outside temperature, °C
}

// Point is a position of a trip's route.
type Point struct {
	At       time.Time
	Lat, Lon float64 // decimal degrees
}

// Export holds one dataset. Only a full export supplies VehicleID and Generation.
type Export struct {
	VehicleID, DatasetID string // the app's identifiers: no VIN
	Generation           int64  // the generation's sequence
	Trips                []Trip // sorted by start
}

// FormatError is an upload that is not AAOS Logging's export, or one incomplete or
// inconsistent.
type FormatError struct{ Reason string }

func (e *FormatError) Error() string { return "not an export of AAOS Logging: " + e.Reason }

func formatErr(format string, a ...any) error { return &FormatError{Reason: fmt.Sprintf(format, a...)} }

// The bounds of what is read, as the developer's integration's: an artifact of at most
// 128 MiB, an archive of at most 10,000 files and 512 MiB once inflated. And an export of
// at most 1 GiB of day files once inflated, all its archives together: its trips are held
// in memory until the last is read, by a process that serves the rest of the API.
const (
	maxManifest      = 16 << 20
	maxArtifact      = 128 << 20
	maxArchiveFiles  = 10_000
	maxArchiveInflat = 512 << 20
)

// maxExportInflat is a variable for the tests alone.
var maxExportInflat uint64 = 1 << 30

var (
	commitName   = regexp.MustCompile(`^commit-(\d{20})-([A-Za-z0-9_-]+)\.json$`)
	artifactPath = regexp.MustCompile(`^V3/Artifacts/[A-Za-z0-9_.-]+\.(json|zip)$`)
	dayName      = regexp.MustCompile(`^(?:days/)?(\d{4}-\d{2}-\d{2})\.json$`)
	digest       = regexp.MustCompile(`^[a-f0-9]{64}$`)
	periods      = map[string]*regexp.Regexp{
		"day_archive": regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`), "month_archive": regexp.MustCompile(`^\d{4}-\d{2}$`),
	}
)

// File is one ZIP as downloaded from Drive.
type File struct {
	Name string
	R    io.ReaderAt
	Size int64
}

var archiveName = regexp.MustCompile(`^(day|month)-(?:archive-)?(\d{4}-\d{2}(?:-\d{2})?)-[A-Za-z0-9_-]+\.zip$`)

// Read accepts a full export, individual archives or a flat ZIP of archives.
// Decide before reading any trips. A failed manifest check must never fall back
// to importing the archives left in an incomplete sync folder.
func Read(files []File) (*Export, error) {
	if len(files) == 0 {
		return nil, formatErr("no files")
	}
	batch := newBatch(Export{})
	batch.days = make(map[string][sha256.Size]byte)
	for _, f := range files {
		z, err := zip.NewReader(f.R, f.Size)
		if err != nil {
			return nil, formatErr("not a ZIP file")
		}
		// A renamed folder export still needs its manifest, even when its
		// outer name looks like a day archive.
		if len(files) == 1 && slices.ContainsFunc(z.File, func(m *zip.File) bool {
			return strings.Contains(m.Name, "Commits/") || strings.Contains(m.Name, "Artifacts/")
		}) {
			return readFolder(z)
		}
		if len(files) == 1 && !archiveName.MatchString(f.Name) {
			// Only a flat selection of named ZIPs is a Drive bundle. Folder paths,
			// including a lone Artifacts directory, require a manifest.
			if len(z.File) == 0 || slices.ContainsFunc(z.File, func(m *zip.File) bool { return !archiveName.MatchString(m.Name) }) {
				return readFolder(z)
			}
			if err := batch.bundle(z); err != nil {
				return nil, err
			}
			break
		}
		if f.Size > maxArtifact {
			return nil, formatErr("archive larger than %d MiB", maxArtifact>>20)
		}
		if err := batch.selected(f.Name, z); err != nil {
			return nil, err
		}
	}
	sortTrips(batch.Trips)
	return &batch.Export, nil
}

// All archives of one upload share the inflation budget and trip IDs.
// Only a selection can have overlapping days and lacks a manifest's trip counts.
type batchReader struct {
	Export
	days map[string][sha256.Size]byte
	seen map[string]bool
	left uint64
}

func newBatch(exp Export) *batchReader {
	return &batchReader{Export: exp, seen: map[string]bool{}, left: maxExportInflat}
}

func (b *batchReader) bundle(z *zip.Reader) error {
	if len(z.File) > maxArchiveFiles {
		return formatErr("too many archives")
	}
	var left uint64 = maxArchiveInflat
	for _, member := range z.File {
		if member.UncompressedSize64 > left {
			return formatErr("more than %d MiB of archives", maxArchiveInflat>>20)
		}
		left -= member.UncompressedSize64
		data, err := readMember(member, maxArtifact)
		if err != nil {
			return err
		}
		inner, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return formatErr("%s: not a ZIP file", member.Name)
		}
		if err := b.selected(member.Name, inner); err != nil {
			return err
		}
	}
	return nil
}

func (b *batchReader) selected(name string, z *zip.Reader) error {
	m := archiveName.FindStringSubmatch(name)
	if m == nil || !periods[m[1]+"_archive"].MatchString(m[2]) {
		return formatErr("expected a daily or monthly trip archive")
	}
	return b.readArchive(z, artifact{RelativePath: name, LogicalType: m[1] + "_archive", Period: m[2]})
}

func readFolder(z *zip.Reader) (*Export, error) {
	files := make(map[string]*zip.File, len(z.File))
	type commit struct {
		seq  int64
		root string
		f    *zip.File
	}
	var commits []commit
	for _, f := range z.File {
		name := strings.TrimPrefix(f.Name, "./")
		files[name] = f
		dir, base := path.Split(name)
		// root is the V3 folder, whose name is not in the ZIP when its Commits and
		// Artifacts are downloaded alone.
		root, ok := strings.CutSuffix(dir, "Commits/")
		if !ok || (root != "" && !strings.HasSuffix(root, "/")) {
			continue
		}
		m := commitName.FindStringSubmatch(base)
		if m == nil {
			continue
		}
		seq, _ := strconv.ParseInt(m[1], 10, 64)
		commits = append(commits, commit{seq, root, f})
	}
	// The car's Backup folder, beside its Sync folder, holds the app's copies of earlier
	// Sync folders, made before it compacts its storage: the same car, older
	// generations. A copy lies under one more Backup folder than the Sync it was made
	// from: only the roots under the fewest are read.
	fewest := -1
	for _, c := range commits {
		if n := backups(c.root); fewest < 0 || n < fewest {
			fewest = n
		}
	}
	var newest []commit
	roots := map[string]bool{}
	for _, c := range commits {
		if backups(c.root) > fewest {
			continue
		}
		roots[c.root] = true
		seq, f, root := c.seq, c.f, c.root
		switch {
		case len(newest) == 0 || seq > newest[0].seq:
			newest = []commit{{seq, root, f}}
		case seq == newest[0].seq:
			newest = append(newest, commit{seq, root, f})
		}
	}
	switch {
	case len(roots) > 1:
		return nil, formatErr("it holds the folders of %d vehicles: download one vehicle's folder", len(roots))
	case len(newest) == 0:
		return nil, formatErr("no Commits/commit-….json: download the vehicle's folder, synced with AAOS Logging's Drive sync V3")
	case len(newest) > 1:
		return nil, formatErr("two commits of the same sequence")
	}
	head := newest[0]
	raw, err := readMember(head.f, maxManifest)
	if err != nil {
		return nil, err
	}
	man, err := parseManifest(raw, path.Base(head.f.Name))
	if err != nil {
		return nil, err
	}
	exp := newBatch(Export{VehicleID: man.VehicleID, DatasetID: man.DatasetID, Generation: man.GenerationSequence})
	for _, a := range man.Artifacts {
		if a.LogicalType != "day_archive" && a.LogicalType != "month_archive" {
			continue
		}
		f, ok := files[head.root+strings.TrimPrefix(a.RelativePath, "V3/")]
		if !ok {
			return nil, formatErr("%s is missing: download the vehicle's whole folder once AAOS Logging has synced it", a.RelativePath)
		}
		data, err := readMember(f, maxArtifact)
		if err != nil {
			return nil, err
		}
		if int64(len(data)) != a.Size {
			return nil, formatErr("%s: %d bytes, the commit says %d", a.RelativePath, len(data), a.Size)
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != a.SHA256 {
			return nil, formatErr("%s: its SHA-256 is not the commit's", a.RelativePath)
		}
		inner, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, formatErr("%s: not a ZIP file", a.RelativePath)
		}
		if err := exp.readArchive(inner, a); err != nil {
			return nil, err
		}
	}
	if int64(len(exp.Trips)) != man.TotalTripCount {
		return nil, formatErr("%d trips, the commit says %d", len(exp.Trips), man.TotalTripCount)
	}
	sortTrips(exp.Trips)
	return &exp.Export, nil
}

// backups is how many folders named Backup a root lies under.
func backups(root string) int { return strings.Count("/"+root, "/Backup/") }

type manifest struct {
	Format             string     `json:"format"`
	FormatVersion      int        `json:"formatVersion"`
	DatasetID          string     `json:"datasetId"`
	VehicleID          string     `json:"vehicleId"`
	GenerationID       string     `json:"generationId"`
	GenerationSequence int64      `json:"generationSequence"`
	TotalTripCount     int64      `json:"totalTripCount"`
	Artifacts          []artifact `json:"artifacts"`
}

type artifact struct {
	LogicalKey   string `json:"logicalKey"`
	LogicalType  string `json:"logicalType"`
	Period       string `json:"period"`
	RelativePath string `json:"relativePath"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	TripCount    int64  `json:"tripCount"`
}

func parseManifest(raw []byte, name string) (manifest, error) {
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, formatErr("%s: %v", name, err)
	}
	match := commitName.FindStringSubmatch(name)
	if m.Format != "aaos-triplog-drive-generation" || m.FormatVersion != 3 {
		return m, formatErr("%s: not a commit of the Drive sync V3", name)
	}
	if seq, _ := strconv.ParseInt(match[1], 10, 64); seq != m.GenerationSequence || match[2] != m.GenerationID {
		return m, formatErr("%s: its name is not its generation's", name)
	}
	if m.DatasetID == "" || m.VehicleID == "" || m.TotalTripCount < 0 {
		return m, formatErr("%s: no dataset, vehicle or trip count", name)
	}
	var trips int64
	paths := map[string]bool{}
	for _, a := range m.Artifacts {
		if !artifactPath.MatchString(a.RelativePath) || paths[a.RelativePath] {
			return m, formatErr("%s: an artifact's path %q", name, a.RelativePath)
		}
		paths[a.RelativePath] = true
		if !digest.MatchString(a.SHA256) || a.Size < 0 || a.Size > maxArtifact || a.TripCount < 0 {
			return m, formatErr("%s: artifact %s", name, a.RelativePath)
		}
		if p, ok := periods[a.LogicalType]; ok {
			if !p.MatchString(a.Period) {
				return m, formatErr("%s: artifact %s's period %q", name, a.RelativePath, a.Period)
			}
			trips += a.TripCount
		}
	}
	if trips != m.TotalTripCount {
		return m, formatErr("%s: its archives hold %d trips, it says %d", name, trips, m.TotalTripCount)
	}
	return m, nil
}

// day is a day file of an archive: the trips that start that day in the export's time
// zone.
type day struct {
	Format              string    `json:"format"`
	FormatVersion       int       `json:"formatVersion"`
	Date                string    `json:"date"`
	TimestampUnit       string    `json:"timestampUnit"`
	StorageUnitSystem   string    `json:"storageUnitSystem"`
	PowerSignConvention string    `json:"powerSignConvention"`
	DatasetID           string    `json:"datasetId"`
	Trips               []rawTrip `json:"trips"`
}

type rawTrip struct {
	TripID            string   `json:"tripId"`
	StartedAt         int64    `json:"startedAt"`
	EndedAt           *int64   `json:"endedAt"`
	StorageUnitSystem string   `json:"storageUnitSystem"`
	DistanceKm        *float64 `json:"distanceKm"`
	EnergyKwh         *float64 `json:"energyKwh"`
	EnergySource      *string  `json:"energySource"`
	VehicleType       *string  `json:"vehicleType"`
	StartLat          *float64 `json:"startLat"`
	StartLon          *float64 `json:"startLon"`
	EndLat            *float64 `json:"endLat"`
	EndLon            *float64 `json:"endLon"`
	Telemetry         []struct {
		RecordedAt                 int64    `json:"recordedAt"`
		BatteryPercent             *float64 `json:"batteryPercent"`
		RangeKm                    *float64 `json:"rangeKm"`
		VehicleOutsideTemperatureC *float64 `json:"vehicleOutsideTemperatureC"`
	} `json:"telemetry"`
	Route []struct {
		RecordedAt int64    `json:"recordedAt"`
		Latitude   *float64 `json:"latitude"`
		Longitude  *float64 `json:"longitude"`
	} `json:"route"`
}

// A selection has no manifest. Learn its dataset from the first day and
// compare overlapping day files byte for byte by digest.
func (b *batchReader) readArchive(z *zip.Reader, a artifact) error {
	found := false
	if len(z.File) > maxArchiveFiles {
		return formatErr("%s: more than %d files", a.RelativePath, maxArchiveFiles)
	}
	var inflated uint64
	before := len(b.Trips)
	names := map[string]bool{}
	for _, f := range z.File {
		if names[f.Name] {
			return formatErr("%s: %s twice", a.RelativePath, f.Name)
		}
		names[f.Name] = true
		// Only the day files hold trips; an archive also has its README and summaries.
		m := dayName.FindStringSubmatch(f.Name)
		if m == nil {
			if b.days != nil && (strings.Contains(f.Name, "Commits/") || strings.Contains(f.Name, "Artifacts/") || strings.HasSuffix(f.Name, ".zip")) {
				return formatErr("unexpected export contents in %s", a.RelativePath)
			}
			continue
		}
		found = true
		if inflated += f.UncompressedSize64; inflated > maxArchiveInflat {
			return formatErr("%s: more than %d MiB once inflated", a.RelativePath, maxArchiveInflat>>20)
		}
		if f.UncompressedSize64 > b.left {
			return formatErr("more than %d MiB of trips once inflated", maxExportInflat>>20)
		}
		b.left -= f.UncompressedSize64
		raw, err := readMember(f, maxArtifact)
		if err != nil {
			return err
		}
		var d day
		if err := json.Unmarshal(raw, &d); err != nil {
			return formatErr("%s/%s: %v", a.RelativePath, f.Name, err)
		}
		where := a.RelativePath + "/" + f.Name
		switch {
		case d.Format != "aaos-triplog-day" || d.FormatVersion != 1:
			return formatErr("%s: not a day file of format 1", where)
		case b.days != nil && d.Trips == nil:
			return formatErr("%s: missing trips", where)
		case d.DatasetID == "" || (b.DatasetID != "" && d.DatasetID != b.DatasetID):
			return formatErr("%s: another dataset's", where)
		case d.TimestampUnit != "unix_ms" || d.StorageUnitSystem != "metric" ||
			d.PowerSignConvention != "positive_consumption_negative_regeneration":
			return formatErr("%s: units other than unix_ms, metric and positive consumption", where)
		case d.Date != m[1] || (a.LogicalType == "day_archive" && d.Date != a.Period) ||
			(a.LogicalType == "month_archive" && d.Date[:7] != a.Period):
			return formatErr("%s: its date is not its archive's", where)
		}
		if _, err := time.Parse(time.DateOnly, d.Date); err != nil {
			return formatErr("%s: invalid date", where)
		}
		if b.days != nil {
			b.DatasetID = d.DatasetID
			sum := sha256.Sum256(raw)
			if prev, ok := b.days[d.Date]; ok {
				if prev != sum {
					return formatErr("conflicting archives for %s", d.Date)
				}
				continue
			}
			b.days[d.Date] = sum
		}
		for _, rt := range d.Trips {
			t, err := convert(rt)
			if err != nil {
				return formatErr("%s: %v", where, err)
			}
			if b.seen[t.ID] {
				return formatErr("trip %q twice", t.ID)
			}
			b.seen[t.ID] = true
			b.Trips = append(b.Trips, t)
		}
	}
	if b.days != nil && !found {
		return formatErr("%s: no day files", a.RelativePath)
	}
	if count := len(b.Trips) - before; b.days == nil && int64(count) != a.TripCount {
		return formatErr("%s: %d trips, the commit says %d", a.RelativePath, count, a.TripCount)
	}
	return nil
}

func convert(rt rawTrip) (Trip, error) {
	switch {
	case rt.TripID == "":
		return Trip{}, errors.New("a trip without its tripId")
	case rt.StorageUnitSystem != "metric":
		return Trip{}, fmt.Errorf("trip %q: units %q", rt.TripID, rt.StorageUnitSystem)
	case rt.StartedAt <= 0 || (rt.EndedAt != nil && *rt.EndedAt < rt.StartedAt):
		return Trip{}, fmt.Errorf("trip %q: its times", rt.TripID)
	}
	t := Trip{
		ID: rt.TripID, Start: time.UnixMilli(rt.StartedAt).UTC(), DistanceKm: rt.DistanceKm, EnergyKWh: rt.EnergyKwh,
		StartLat: rt.StartLat, StartLon: rt.StartLon, EndLat: rt.EndLat, EndLon: rt.EndLon,
	}
	if rt.EndedAt != nil {
		end := time.UnixMilli(*rt.EndedAt).UTC()
		t.End = &end
	}
	if rt.EnergySource != nil {
		t.EnergySource = *rt.EnergySource
	}
	if rt.VehicleType != nil {
		t.VehicleType = *rt.VehicleType
	}
	for _, s := range rt.Telemetry {
		if s.RecordedAt <= 0 {
			return Trip{}, fmt.Errorf("trip %q: a sample's time", rt.TripID)
		}
		t.Telemetry = append(t.Telemetry, Sample{
			At: time.UnixMilli(s.RecordedAt).UTC(), BatteryPercent: s.BatteryPercent, RangeKm: s.RangeKm,
			OutsideTempC: s.VehicleOutsideTemperatureC,
		})
	}
	for _, p := range rt.Route {
		if p.RecordedAt <= 0 {
			return Trip{}, fmt.Errorf("trip %q: a route point's time", rt.TripID)
		}
		// A point without both coordinates is no position: left out.
		if p.Latitude != nil && p.Longitude != nil {
			t.Route = append(t.Route, Point{At: time.UnixMilli(p.RecordedAt).UTC(), Lat: *p.Latitude, Lon: *p.Longitude})
		}
	}
	return t, nil
}

// sortTrips sorts the trips by start, then ID.
func sortTrips(trips []Trip) {
	slices.SortFunc(trips, func(a, b Trip) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// readMember reads a file of a ZIP, at most limit bytes once inflated.
func readMember(f *zip.File, limit int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(limit) { //nolint:gosec // limit is one of the positive bounds above
		return nil, formatErr("%s: larger than %d MiB", f.Name, limit>>20)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, formatErr("%s: %v", f.Name, err)
	}
	defer rc.Close()
	// The upload is already on disk: a failure to read it is its own, a corrupt ZIP.
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	switch {
	case err != nil:
		return nil, formatErr("%s: %v", f.Name, err)
	case int64(len(data)) > limit:
		return nil, formatErr("%s: larger than %d MiB", f.Name, limit>>20)
	}
	return data, nil
}
