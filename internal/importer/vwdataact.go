package importer

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"runsten/internal/core"
	"runsten/internal/vwdataact"
)

// SourceVWDataAct is the Volkswagen group's EU Data Act portal, whose one-time export
// the user uploads.
const SourceVWDataAct = "vw_data_act"

// NoHistoryError is an export of the portal without a charging session: the incomplete
// first delivery the portal often makes, or the export of a car whose backend records
// none. Records are those it holds.
type NoHistoryError struct{ Records int }

func (e *NoHistoryError) Error() string {
	return fmt.Sprintf("the export holds no charging session (%d records): the portal often delivers an incomplete "+
		"export first, to be requested again; when the next one holds none either, it records none for this car", e.Records)
}

// OtherCarError is an export of another car than the vehicle: VIN is the export's.
type OtherCarError struct{ VIN string }

func (e *OtherCarError) Error() string { return "the export is the one of " + e.VIN }

// vinPattern is a whole VIN: an export whose owner masked it tells no car apart.
var vinPattern = regexp.MustCompile(`^[A-HJ-NPR-Z0-9]{17}$`)

// VWDataAct imports the charging sessions of the one-time export of the Volkswagen
// group's EU Data Act portal, r of size bytes: the ZIP the portal gives, or its JSON
// file. The export holds no trip and no position: neither is imported. A session is
// identified by the backend's identifier: a later export, which repeats the sessions of
// an earlier one, adds the new ones and leaves the others as they are. An upload that
// is not the export returns a *vwdataact.FormatError, the export of another car than
// the one of vin an *OtherCarError, one without a session a *NoHistoryError; nothing is
// written then.
func (f *Files) VWDataAct(ctx context.Context, accountID, vehicleID, vin string, r io.ReaderAt, size int64) (Report, error) {
	exp, err := vwdataact.Read(ctx, r, size)
	if err != nil {
		return Report{}, fmt.Errorf("export: %w", err)
	}
	if theirs := strings.ToUpper(exp.VIN); vinPattern.MatchString(theirs) && vin != "" && !strings.EqualFold(theirs, vin) {
		return Report{}, &OtherCarError{VIN: theirs}
	}
	if len(exp.Sessions) == 0 {
		return Report{}, &NoHistoryError{Records: exp.Records}
	}
	at := f.clk.Now()
	var out []core.Charge
	invalid := 0
	seen := make(map[string]bool, len(exp.Sessions))
	for _, s := range exp.Sessions {
		c, ok := convertVWSession(s, at)
		switch {
		case !ok:
			invalid++
		case !seen[c.Import.V.SourceID] && charged(c):
			seen[c.Import.V.SourceID] = true
			out = append(out, c)
		}
	}
	res, err := f.store.SaveImport(ctx, accountID, vehicleID, nil, out)
	if err != nil {
		return Report{}, fmt.Errorf("saving: %w", err)
	}
	return Report{Result: res, Invalid: invalid}, nil
}

// charged tells a session that charged from one that only plugged the car in: a wallbox
// waiting for the sun, or a full battery, opens sessions that add nothing. Those are
// left out, uncounted.
func charged(c core.Charge) bool {
	return (c.EnergyPowerKWh.OK && c.EnergyPowerKWh.V > 0) ||
		(c.StartSoC.OK && c.EndSoC.OK && c.EndSoC.V > c.StartSoC.V)
}

// convertVWSession converts a session of the export: the charge is its charging, from
// the first report of it to the last, not the time the plug stayed in. Its energy is
// the backend's count, in steps of 0.5 kWh, of which the portal does not say where it
// is metered; a session without it takes the sum of its power curve's, which equals it
// where both are given. A session without its starting level takes the final one less
// the gain the backend computed. A session that lacks either time, or whose figures
// are out of bounds, is left out.
func convertVWSession(s vwdataact.Session, at time.Time) (core.Charge, bool) {
	if s.Start.IsZero() || s.Stop.IsZero() || s.Stop.Before(s.Start) {
		return core.Charge{}, false
	}
	id := s.ID
	if !sourceIDPattern.MatchString(id) {
		id = strconv.FormatInt(s.Start.UnixMilli(), 10)
	}
	c := core.Charge{
		DetectedAt: at.UTC(), Start: exact(s.Start), End: exact(s.Stop), Sources: []string{SourceVWDataAct},
		Import: core.Some(core.Import{Source: SourceVWDataAct, SourceID: id, ImportedAt: at}, at),
	}
	startSoC := s.StartSoC
	if startSoC == nil && s.EndSoC != nil && s.DeltaSoC != nil {
		v := *s.EndSoC - *s.DeltaSoC
		startSoC = &v
	}
	energy := s.EnergyKWh
	if energy == nil {
		energy = s.CurveEnergyKWh
	}
	var ok bool
	if c.StartSoC, ok = soc(startSoC, at); !ok {
		return core.Charge{}, false
	}
	if c.EndSoC, ok = soc(s.EndSoC, at); !ok {
		return core.Charge{}, false
	}
	if c.EnergyPowerKWh, ok = nonNegative(energy, at); !ok {
		return core.Charge{}, false
	}
	if c.AveragePowerKW, ok = nonNegative(s.AveragePowerKW, at); !ok {
		return core.Charge{}, false
	}
	// A session the backend filled in part tells no average: the energy over the charging.
	if hours := s.Stop.Sub(s.Start).Hours(); !c.AveragePowerKW.OK && c.EnergyPowerKWh.OK && hours > 0 {
		c.AveragePowerKW = core.Some(c.EnergyPowerKWh.V/hours, at)
	}
	switch strings.ToUpper(s.Type) {
	case "AC":
		c.Type = core.Some(core.AC, at)
	case "DC":
		c.Type = core.Some(core.DC, at)
	}
	return c, true
}
