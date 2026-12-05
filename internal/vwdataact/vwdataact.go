// Package vwdataact reads the one-time export of the Volkswagen group's EU Data Act
// portal (eu-data-act.vwgroup-datahub.com: Volkswagen, Audi, Cupra, SEAT, Škoda), the
// "historical data" an owner asks for and downloads: a ZIP of one JSON file, or that
// file, a flat list of records {dataFieldName, value, timestampUtc}, every value a
// string.
//
// It reads the charging sessions the group's backend recorded, chargingSession.[n].*,
// with the energy of their power curve, powerCurve.[n].timeCurve.[m].deltaChargeEnergy,
// and returns their values as they are. The rest of the export (the car's state, its
// time series, which differ from a model to another) is passed over.
package vwdataact

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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

// Export is what an export holds of a car's charging.
type Export struct {
	// VIN is the car's, as the export tells it; empty when it tells none.
	VIN string
	// Sessions are the charging sessions, in the export's order.
	Sessions []Session
	// Records counts the records read, whatever they tell: an export of a few hundred
	// without a session is the portal's incomplete first delivery.
	Records int
}

// Session is a charging session of the export: from the plug connected to the plug
// removed, the charging itself between Start and Stop. A session may lack any of its
// fields: a time is then zero, a figure nil.
type Session struct {
	// ID is the backend's identifier of the session, a UUID, the same in every export
	// that holds it. The session's index in the export is only its place there.
	ID                                string
	Connected, Start, Stop, Unplugged time.Time
	StartSoC, EndSoC, DeltaSoC        *float64 // %
	EnergyKWh                         *float64 // totalEnergyCharged, in steps of 0.5 kWh
	AveragePowerKW, PeakPowerKW       *float64
	// Type is the session's chargeType, as given: AC or DC.
	Type string
	// CurveEnergyKWh is the sum of the energy the session's power curve adds point by
	// point, nil when the export has no curve for it: the session's energy when the
	// session itself tells none.
	CurveEnergyKWh *float64
}

// FormatError is an upload that is not the portal's export.
type FormatError struct{ Reason string }

func (e *FormatError) Error() string {
	return "not an export of the Volkswagen group's EU Data Act portal: " + e.Reason
}

func formatErr(format string, a ...any) error { return &FormatError{Reason: fmt.Sprintf(format, a...)} }

// The bounds of what is read. An export is read as a stream, only its sessions kept: a
// car's is up to a few hundred megabytes of JSON (270 MB is the largest reported), some twenty times less zipped.
const (
	maxMembers        = 100
	maxSessions       = 100_000
	maxInflated int64 = 512 << 20
)

// Read reads an export, the ZIP the portal gives or the JSON file it holds, r of size
// bytes. An upload that is neither, or a ZIP without the export's JSON, returns a
// *FormatError. An export without a charging session is no error: Sessions is empty.
// A context that ends stops the reading, with its error.
func Read(ctx context.Context, r io.ReaderAt, size int64) (Export, error) {
	return readWithin(ctx, r, size, maxInflated)
}

// readWithin is Read with the bound of what the export may inflate to.
func readWithin(ctx context.Context, r io.ReaderAt, size, limit int64) (Export, error) {
	rd := reader{ctx: ctx, left: limit, limit: limit}
	head := make([]byte, len(zipMagic))
	n, err := r.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return Export{}, fmt.Errorf("reading the upload: %w", err)
	}
	if bytes.Equal(head[:n], zipMagic) {
		err = rd.zip(r, size)
	} else {
		err = rd.bounded(io.NewSectionReader(r, 0, size))
	}
	if err != nil {
		return Export{}, err
	}
	return rd.out, nil
}

var zipMagic = []byte("PK\x03\x04")

type reader struct {
	ctx   context.Context //nolint:containedctx // the reading of one export, no longer
	out   Export
	left  int64 // bytes that may still be read once inflated
	limit int64 // what the export may inflate to, for the refusal
}

// zip reads every JSON file of the ZIP: the portal gives one, named after the VIN.
func (r *reader) zip(ra io.ReaderAt, size int64) error {
	z, err := zip.NewReader(ra, size)
	if err != nil {
		return formatErr("the ZIP is unreadable: %v", err)
	}
	members := 0
	for _, f := range z.File {
		base := path.Base(f.Name)
		if f.FileInfo().IsDir() || !strings.EqualFold(path.Ext(base), ".json") ||
			strings.HasPrefix(base, "._") || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		if members++; members > maxMembers {
			return formatErr("more than %d files in the ZIP", maxMembers)
		}
		// The header may lie: the stream is bounded as it is read too.
		if f.UncompressedSize64 > uint64(r.left) { //nolint:gosec // left is never negative
			return r.tooLarge()
		}
		rc, err := f.Open()
		if err != nil {
			return formatErr("%s: %v", f.Name, err)
		}
		err = r.bounded(rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	if members == 0 {
		return formatErr("no JSON file in the ZIP")
	}
	return nil
}

func (r *reader) tooLarge() error {
	return formatErr("more than %d MiB once unzipped", r.limit>>20)
}

// bounded reads a JSON file of the export, within what may still be inflated.
func (r *reader) bounded(rd io.Reader) error {
	lr := &io.LimitedReader{R: rd, N: r.left + 1}
	err := r.file(cancellable{ctx: r.ctx, r: lr})
	r.left = max(lr.N-1, 0)
	// A reading the context stopped is no malformed export.
	if cerr := r.ctx.Err(); cerr != nil {
		return fmt.Errorf("reading the export: %w", cerr)
	}
	if lr.N == 0 {
		return r.tooLarge()
	}
	return err
}

// cancellable reads until its context ends: each read looks at it, whatever the size
// of the file and of its records.
type cancellable struct {
	ctx context.Context //nolint:containedctx // the reading of one export, no longer
	r   io.Reader
}

func (c cancellable) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err //nolint:wrapcheck // bounded tells what was being read
	}
	return c.r.Read(p) //nolint:wrapcheck // an io.Reader passes its reader's errors on
}

// record is a record of the export. Its name and its value are strings; a record may
// have no value, and one whose name is none is passed over, not refused.
// Its timestampUtc is not read: on a session's records it is the session's end in
// seconds taken for milliseconds, a date of January 1970, the real times being values.
type record struct {
	Name  any `json:"dataFieldName"`
	Value any `json:"value"`
}

// file reads one JSON file: {"vin", "userId", "Data": [record…]}, in any order. The
// user's identifier is passed over, never kept.
func (r *reader) file(rd io.Reader) error {
	br := bufio.NewReader(rd)
	if bom, err := br.Peek(3); err == nil && bytes.Equal(bom, []byte("\xef\xbb\xbf")) {
		_, _ = br.Discard(3)
	}
	dec := json.NewDecoder(br)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return formatErr("neither a ZIP nor the export's JSON file")
	}
	f := file{sessions: map[int]*Session{}, curves: map[int]*curve{}}
	data := false
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return formatErr("the JSON is cut short or corrupt: %v", err)
		}
		switch key {
		case "vin":
			var vin any
			if err := dec.Decode(&vin); err != nil {
				return formatErr("the JSON is cut short or corrupt: %v", err)
			}
			// A ZIP of several files is one car's: its sessions go to one vehicle.
			if s, ok := vin.(string); ok && strings.TrimSpace(s) != "" {
				s = strings.TrimSpace(s)
				if r.out.VIN != "" && !strings.EqualFold(r.out.VIN, s) {
					return formatErr("the ZIP holds the exports of several cars")
				}
				r.out.VIN = s
			}
		case "Data":
			if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
				return formatErr("its Data is not a list of records")
			}
			data = true
			for dec.More() {
				var rec record
				if err := dec.Decode(&rec); err != nil {
					return formatErr("a record is unreadable: %v", err)
				}
				r.out.Records++
				if err := f.record(rec); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil {
				return formatErr("the JSON is cut short or corrupt: %v", err)
			}
		default:
			var skipped json.RawMessage
			if err := dec.Decode(&skipped); err != nil {
				return formatErr("the JSON is cut short or corrupt: %v", err)
			}
		}
	}
	if !data {
		return formatErr("the JSON file has no Data")
	}
	// More is false at the end of the input as at the object's: a file cut short, or one
	// with anything after it, is not the export.
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return formatErr("the JSON is cut short or corrupt")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return formatErr("the JSON has content after its end")
	}
	r.out.Sessions = append(r.out.Sessions, f.joined()...)
	return nil
}

// file is what a JSON file holds, by the indices of its records' names: they are places
// in this file, which another file or another export numbers otherwise.
type file struct {
	sessions map[int]*Session
	curves   map[int]*curve
}

// curve is a power curve: the session it is of, and the energy its points add.
type curve struct {
	session string
	energy  float64
	points  int
}

const (
	sessionPrefix = "chargingSession.["
	curvePrefix   = "powerCurve.["
)

// record reads a record of a session or of a power curve; any other is passed over, and
// so is one without a value.
func (f *file) record(rec record) error {
	name, named := rec.Name.(string)
	value, ok := rec.Value.(string)
	if !named || !ok {
		return nil
	}
	value = strings.TrimSpace(value)
	if rest, ok := strings.CutPrefix(name, sessionPrefix); ok {
		i, field, ok := indexed(rest)
		if !ok {
			return nil
		}
		s := f.sessions[i]
		if s == nil {
			if len(f.sessions) >= maxSessions {
				return formatErr("more than %d charging sessions", maxSessions)
			}
			s = &Session{}
			f.sessions[i] = s
		}
		s.set(field, value)
		return nil
	}
	if rest, ok := strings.CutPrefix(name, curvePrefix); ok {
		i, field, ok := indexed(rest)
		if !ok {
			return nil
		}
		c := f.curves[i]
		if c == nil {
			if len(f.curves) >= maxSessions {
				return formatErr("more than %d power curves", maxSessions)
			}
			c = &curve{}
			f.curves[i] = c
		}
		switch {
		case field == "sessionId":
			c.session = value
		case strings.HasPrefix(field, "timeCurve.[") && strings.HasSuffix(field, "].deltaChargeEnergy"):
			if kwh := number(value); kwh != nil && *kwh >= 0 {
				c.energy += *kwh
				c.points++
			}
		}
	}
	return nil
}

// indexed cuts "3].startSoc" into 3 and startSoc.
func indexed(rest string) (int, string, bool) {
	index, field, ok := strings.Cut(rest, "].")
	if !ok {
		return 0, "", false
	}
	i, err := strconv.Atoi(index)
	if err != nil || i < 0 {
		return 0, "", false
	}
	return i, field, true
}

func (s *Session) set(field, value string) {
	switch field {
	case "sessionId":
		s.ID = value
	case "connectionTimestamp":
		s.Connected = instant(value)
	case "startChargingTimestamp":
		s.Start = instant(value)
	case "stopChargingTimestamp":
		s.Stop = instant(value)
	case "disconnectionTimestamp":
		s.Unplugged = instant(value)
	case "startSoc":
		s.StartSoC = number(value)
	case "endSoc":
		s.EndSoC = number(value)
	case "deltaSoc":
		s.DeltaSoC = number(value)
	case "totalEnergyCharged":
		s.EnergyKWh = number(value)
	case "averageChargePower":
		s.AveragePowerKW = number(value)
	case "peakChargePower":
		s.PeakPowerKW = number(value)
	case "chargeType":
		s.Type = value
	}
}

// joined is the file's sessions in the order of their indices, each with the energy of
// the curve that names it: by the session's identifier, the curve's index being its
// place among the curves.
func (f *file) joined() []Session {
	energies := make(map[string]float64, len(f.curves))
	for _, c := range f.curves {
		if c.session != "" && c.points > 0 {
			energies[c.session] += c.energy
		}
	}
	indices := make([]int, 0, len(f.sessions))
	for i := range f.sessions {
		indices = append(indices, i)
	}
	slices.Sort(indices)
	out := make([]Session, 0, len(indices))
	for _, i := range indices {
		s := *f.sessions[i]
		if kwh, ok := energies[s.ID]; ok && s.ID != "" {
			s.CurveEnergyKWh = &kwh
		}
		out = append(out, s)
	}
	return out
}

// The times of a session's values: UTC to the second, as the portal writes them; and
// the forms it uses elsewhere, in case a later export writes a session's so.
var layouts = []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02 15:04:05"}

// instant is the time a value tells, zero when it tells none; one without a zone is UTC.
func instant(value string) time.Time {
	for _, layout := range layouts {
		if t, err := time.Parse(layout, value); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// number is the figure a value tells, nil when it tells none. The portal writes some
// with their unit after them ("59570 km"): the figure is the first word.
func number(value string) *float64 {
	word, _, _ := strings.Cut(value, " ")
	v, err := strconv.ParseFloat(word, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}
