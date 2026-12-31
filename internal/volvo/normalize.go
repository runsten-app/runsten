package volvo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"runsten/internal/core"
)

// kmPerMile converts electricRange and distances reported in miles (market-dependent).
const kmPerMile = 1.609344

// Source names the Volvo Cars API among the sources of readings.
const Source = "volvo"

// Normalizer reads the stored responses of the Volvo Cars API into snapshots, for the
// derivation.
type Normalizer struct{}

// Kinds returns the kinds of response Normalize reads.
func (Normalizer) Kinds() []core.Kind { return kinds(NormalizedEndpoints()...) }

// StateKinds returns the kinds the current state reads beyond Kinds: the doors and the
// windows, read hourly, which the derivation leaves out.
func (Normalizer) StateKinds() []core.Kind { return kinds(Doors, Windows) }

// SleepKinds returns none: the API does not tell whether the car sleeps.
func (Normalizer) SleepKinds() []core.Kind { return nil }

// ClimateKinds returns none: the API does not tell whether the climate runs.
func (Normalizer) ClimateKinds() []core.Kind { return nil }

// EnergyKinds returns the kinds holding the energy state: the state of charge, the range
// and the charging power.
func (Normalizer) EnergyKinds() []core.Kind { return kinds(EnergyState) }

// Normalize reads a stored response of kind k.
func (Normalizer) Normalize(k core.Kind, raw []byte) (core.Snapshot, error) {
	if k.Source != Source {
		return core.Snapshot{}, fmt.Errorf("normalize: source %q is not %s", k.Source, Source)
	}
	return Normalize(Endpoint(k.Endpoint), raw)
}

func kinds(eps ...Endpoint) []core.Kind {
	out := make([]core.Kind, len(eps))
	for i, ep := range eps {
		out[i] = core.Kind{Source: Source, Endpoint: string(ep)}
	}
	return out
}

// NormalizedEndpoints lists the endpoints the derivation reads; Normalize reads the
// doors and the windows too (StateKinds), the others carry nothing the domain uses.
func NormalizedEndpoints() []Endpoint {
	return []Endpoint{EngineStatus, EnergyState, Odometer, Location, Statistics, Details, Fuel}
}

// Normalize converts a raw response of ep into a vendor-neutral snapshot. A value that
// is null, missing, in error (PROPERTY_NOT_SUPPORTED, PROPERTY_NOT_FOUND…), in an unknown unit
// or with an unknown enum value is absent, never zero.
func Normalize(ep Endpoint, raw []byte) (core.Snapshot, error) {
	var s core.Snapshot
	var err error
	switch ep {
	case EngineStatus:
		err = normalizeEngine(raw, &s)
	case EnergyState:
		err = normalizeEnergy(raw, &s)
	case Odometer:
		err = normalizeOdometer(raw, &s)
	case Location:
		err = normalizeLocation(raw, &s)
	case Statistics:
		err = normalizeStatistics(raw, &s)
	case Details:
		err = normalizeDetails(raw, &s)
	case Fuel:
		err = normalizeFuel(raw, &s)
	case Doors:
		err = normalizeDoors(raw, &s)
	case Windows:
		err = normalizeWindows(raw, &s)
	default:
		return s, nil
	}
	if err != nil {
		return core.Snapshot{}, fmt.Errorf("normalize %s: %w", ep, err)
	}
	return s, nil
}

// cvValue is a Connected Vehicle value: {timestamp, unit, value}.
type cvValue struct {
	Timestamp string          `json:"timestamp"`
	Unit      *string         `json:"unit"`
	Value     json.RawMessage `json:"value"`
}

func (v *cvValue) number(convert func(float64, string) (float64, bool)) core.Value[float64] {
	if v == nil || v.Unit == nil {
		return core.Value[float64]{}
	}
	n, ok := number(v.Value)
	if !ok {
		return core.Value[float64]{}
	}
	if n, ok = convert(n, *v.Unit); !ok {
		return core.Value[float64]{}
	}
	return core.Some(n, timestamp(v.Timestamp))
}

// energyValue is an Energy v2 value: {status, value, unit, updatedAt}, or
// {status: ERROR, code, message}.
type energyValue struct {
	Status    string          `json:"status"`
	Value     json.RawMessage `json:"value"`
	Unit      string          `json:"unit"`
	UpdatedAt string          `json:"updatedAt"`
}

func (v *energyValue) ok() bool { return v != nil && v.Status == "OK" }

func (v *energyValue) number(convert func(float64, string) (float64, bool)) core.Value[float64] {
	if !v.ok() {
		return core.Value[float64]{}
	}
	n, ok := number(v.Value)
	if !ok {
		return core.Value[float64]{}
	}
	if n, ok = convert(n, v.Unit); !ok {
		return core.Value[float64]{}
	}
	return core.Some(n, timestamp(v.UpdatedAt))
}

func energyEnum[T ~string](v *energyValue, values map[string]T) core.Value[T] {
	if !v.ok() {
		return core.Value[T]{}
	}
	return enum(v.Value, timestamp(v.UpdatedAt), values)
}

func enum[T ~string](raw json.RawMessage, at time.Time, values map[string]T) core.Value[T] {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return core.Value[T]{}
	}
	t, ok := values[s]
	if !ok {
		return core.Value[T]{}
	}
	return core.Some(t, at)
}

func number(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0, false
	}
	var n float64
	if json.Unmarshal(raw, &n) != nil {
		return 0, false
	}
	return n, true
}

// text reads a string; an empty one is absent, like null.
func text(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) != nil || s == "" {
		return "", false
	}
	return s, true
}

// timestamp parses a vehicle timestamp; zero if missing or unreadable.
func timestamp(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func km(v float64, unit string) (float64, bool) {
	switch unit {
	case "km":
		return v, true
	case "mi", "miles":
		return v * kmPerMile, true
	}
	return 0, false
}

func percent(v float64, unit string) (float64, bool) {
	return v, unit == "percentage" || unit == "%"
}

func watts(v float64, unit string) (float64, bool) {
	switch unit {
	case "watts", "W":
		return v, true
	case "kW":
		return v * 1000, true
	}
	return 0, false
}

func amperes(v float64, unit string) (float64, bool) { return v, unit == "ampere" || unit == "A" }

func minutes(v float64, unit string) (float64, bool) { return v, unit == "minutes" || unit == "min" }

func kWhPer100km(v float64, unit string) (float64, bool) { return v, unit == "kWh/100km" }

// Assumption: litres everywhere, the only unit seen; another one is unknown, never converted
// by guess.
func litres(v float64, unit string) (float64, bool) { return v, unit == "l" }

func litresPer100km(v float64, unit string) (float64, bool) { return v, unit == "l/100km" }

func normalizeEngine(raw []byte, s *core.Snapshot) error {
	var v struct {
		Data struct {
			EngineStatus *cvValue `json:"engineStatus"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err //nolint:wrapcheck // wrapped by Normalize
	}
	s.Covers = core.FieldEngine
	if e := v.Data.EngineStatus; e != nil {
		// Assumption: an electric vehicle reports RUNNING while driving, as the simulator does.
		s.Engine = enum(e.Value, timestamp(e.Timestamp), map[string]core.EngineState{
			"RUNNING": core.EngineRunning, "STOPPED": core.EngineStopped,
		})
	}
	return nil
}

func normalizeEnergy(raw []byte, s *core.Snapshot) error {
	var v struct {
		BatteryChargeLevel       *energyValue `json:"batteryChargeLevel"`
		ElectricRange            *energyValue `json:"electricRange"`
		ChargerConnectionStatus  *energyValue `json:"chargerConnectionStatus"`
		ChargingStatus           *energyValue `json:"chargingStatus"`
		ChargingType             *energyValue `json:"chargingType"`
		ChargingPower            *energyValue `json:"chargingPower"`
		TargetBatteryChargeLevel *energyValue `json:"targetBatteryChargeLevel"`
		TimeToTarget             *energyValue `json:"estimatedChargingTimeToTargetBatteryChargeLevel"`
		ChargingCurrentLimit     *energyValue `json:"chargingCurrentLimit"`
		BatteryHealth            *energyValue `json:"batteryHealth"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err //nolint:wrapcheck // wrapped by Normalize
	}
	s.Covers = core.FieldSoC | core.FieldRange | core.FieldCharging | core.FieldConnection |
		core.FieldChargeType | core.FieldPower | core.FieldTargetSoC | core.FieldChargeDetails |
		core.FieldStateOfHealth
	s.SoC = v.BatteryChargeLevel.number(percent)
	s.RangeKm = v.ElectricRange.number(km)
	s.Connection = energyEnum(v.ChargerConnectionStatus, map[string]core.Connection{
		"CONNECTED": core.Connected, "DISCONNECTED": core.Disconnected, "FAULT": core.ConnectionFault,
	})
	s.Charging = energyEnum(v.ChargingStatus, map[string]core.ChargingStatus{
		"IDLE": core.ChargingIdle, "CHARGING": core.ChargingActive, "DONE": core.ChargingDone,
		"SCHEDULED": core.ChargingScheduled, "DISCHARGING": core.ChargingDischarging, "ERROR": core.ChargingError,
	})
	s.ChargeType = energyEnum(v.ChargingType, map[string]core.ChargeType{
		"AC": core.AC, "DC": core.DC, "NONE": core.NoCharge,
	})
	s.PowerW = v.ChargingPower.number(watts)
	s.TargetSoC = v.TargetBatteryChargeLevel.number(percent)
	s.CurrentLimitA = v.ChargingCurrentLimit.number(amperes)
	// A vehicle that does not report it answers ERROR (PROPERTY_NOT_FOUND): unknown. A
	// state of health is a share of the capacity when new, above 0 and not above 100.
	if h := v.BatteryHealth.number(percent); h.OK && h.V > 0 && h.V <= 100 {
		s.StateOfHealthPct = h
	}
	// Zero out of a charge: no time left to tell.
	if m := v.TimeToTarget.number(minutes); m.OK && m.V > 0 {
		s.TimeLeft = core.Some(core.TimeLeft{Duration: time.Duration(m.V * float64(time.Minute)), To: core.ToTarget}, m.At)
	}
	return nil
}

func normalizeOdometer(raw []byte, s *core.Snapshot) error {
	var v struct {
		Data struct {
			Odometer *cvValue `json:"odometer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err //nolint:wrapcheck // wrapped by Normalize
	}
	s.Covers = core.FieldOdometer
	s.OdometerKm = v.Data.Odometer.number(km)
	return nil
}

func normalizeLocation(raw []byte, s *core.Snapshot) error {
	var v struct {
		Data struct {
			Geometry struct {
				Coordinates []*float64 `json:"coordinates"` // GeoJSON: longitude, latitude, altitude
			} `json:"geometry"`
			Properties struct {
				Timestamp string `json:"timestamp"`
			} `json:"properties"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err //nolint:wrapcheck // wrapped by Normalize
	}
	s.Covers = core.FieldPosition
	if c := v.Data.Geometry.Coordinates; len(c) >= 2 && c[0] != nil && c[1] != nil {
		s.Position = core.Some(core.Position{Lat: *c[1], Lon: *c[0]}, timestamp(v.Data.Properties.Timestamp))
	}
	return nil
}

func normalizeStatistics(raw []byte, s *core.Snapshot) error {
	var v struct {
		Data struct {
			TripMeterAutomatic                *cvValue `json:"tripMeterAutomatic"`
			AverageEnergyConsumptionAutomatic *cvValue `json:"averageEnergyConsumptionAutomatic"`
			AverageFuelConsumptionAutomatic   *cvValue `json:"averageFuelConsumptionAutomatic"`
			DistanceToEmptyTank               *cvValue `json:"distanceToEmptyTank"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err //nolint:wrapcheck // wrapped by Normalize
	}
	s.Covers = core.FieldTripMeter | core.FieldConsumption | core.FieldFuelUse
	s.TripMeterKm = v.Data.TripMeterAutomatic.number(km)
	s.ConsumptionKWhPer100km = v.Data.AverageEnergyConsumptionAutomatic.number(kWhPer100km)
	s.ConsumptionLPer100km = v.Data.AverageFuelConsumptionAutomatic.number(litresPer100km)
	s.FuelRangeKm = v.Data.DistanceToEmptyTank.number(km)
	return nil
}

func normalizeFuel(raw []byte, s *core.Snapshot) error {
	var v struct {
		Data struct {
			FuelAmount *cvValue `json:"fuelAmount"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err //nolint:wrapcheck // wrapped by Normalize
	}
	s.Covers = core.FieldFuel
	s.FuelL = v.Data.FuelAmount.number(litres)
	return nil
}

func normalizeDetails(raw []byte, s *core.Snapshot) error {
	var v struct {
		Data struct {
			BatteryCapacityKWH json.RawMessage `json:"batteryCapacityKWH"`
			ModelYear          json.RawMessage `json:"modelYear"`
			FuelType           json.RawMessage `json:"fuelType"`
			Descriptions       struct {
				Model json.RawMessage `json:"model"`
			} `json:"descriptions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err //nolint:wrapcheck // wrapped by Normalize
	}
	sheet, err := detailsSheet(raw)
	if err != nil {
		return err
	}
	// No timestamp on vehicle details.
	s.Covers = core.FieldCapacity | core.FieldModel | core.FieldSheet
	if sheet != (core.Sheet{}) {
		s.Sheet = core.Some(sheet, time.Time{})
	}
	if n, ok := number(v.Data.BatteryCapacityKWH); ok && n > 0 {
		s.CapacityKWh = core.Some(n, time.Time{})
	}
	if m, ok := text(v.Data.Descriptions.Model); ok {
		s.Family = core.Some(m, time.Time{})
	}
	if y, ok := number(v.Data.ModelYear); ok && y > 0 && y == math.Trunc(y) {
		s.ModelYear = core.Some(int(y), time.Time{})
	}
	if f, ok := text(v.Data.FuelType); ok {
		s.Powertrain = core.Some(powertrain(f), time.Time{})
		if k, ok := fuelKind(f); ok {
			s.FuelKind = core.Some(k, time.Time{})
		}
	}
	return nil
}

// The words of the details' sheet; any other is left out.
var (
	gearboxes = map[string]core.Gearbox{"AUTOMATIC": core.Automatic, "MANUAL": core.Manual}
	drives    = map[string]core.Drive{
		"FWD": core.FrontWheelDrive, "RWD": core.RearWheelDrive, "AWD": core.AllWheelDrive,
	}
	steerings = map[string]core.Steering{"LEFT": core.LeftHand, "RIGHT": core.RightHand}
)

// detailsSheet reads what the details tell of the vehicle beyond its model. Observed on
// the vehicles of 2026-10: driveType FWD, RWD or AWD; firstRegistrationDate a local
// date-time without a zone (2025-12-10T00:00:00), its day taken; engineCapacityCc only
// for an engine; specifications missing altogether on some vehicles. MANUAL and RIGHT
// are assumptions, never seen.
func detailsSheet(raw []byte) (core.Sheet, error) {
	var v struct {
		Data struct {
			ExternalColour json.RawMessage `json:"externalColour"`
			Gearbox        json.RawMessage `json:"gearbox"`
			Descriptions   struct {
				Steering   json.RawMessage `json:"steering"`
				Upholstery json.RawMessage `json:"upholstery"`
			} `json:"descriptions"`
			Specifications struct {
				DriveType             json.RawMessage `json:"driveType"`
				EnginePowerKw         json.RawMessage `json:"enginePowerKw"`
				EngineCapacityCc      json.RawMessage `json:"engineCapacityCc"`
				FirstRegistrationDate json.RawMessage `json:"firstRegistrationDate"`
				GrossWeightKg         json.RawMessage `json:"grossWeightKg"`
				NumberOfSeats         json.RawMessage `json:"numberOfSeats"`
			} `json:"specifications"`
			Images struct {
				Exterior json.RawMessage `json:"exteriorImageUrl"`
			} `json:"images"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return core.Sheet{}, err //nolint:wrapcheck // wrapped by Normalize
	}
	d, spec := v.Data, v.Data.Specifications
	str := func(raw json.RawMessage) string {
		t, _ := text(raw)
		return strings.TrimSpace(t)
	}
	sheet := core.Sheet{
		Colour:        str(d.ExternalColour),
		Upholstery:    str(d.Descriptions.Upholstery),
		Gearbox:       word(d.Gearbox, gearboxes),
		Drive:         word(spec.DriveType, drives),
		Steering:      word(d.Descriptions.Steering, steerings),
		PowerKW:       positive(spec.EnginePowerKw),
		EngineCC:      whole(spec.EngineCapacityCc),
		GrossWeightKg: whole(spec.GrossWeightKg),
		Seats:         whole(spec.NumberOfSeats),
		Picture:       str(d.Images.Exterior),
	}
	if t, err := time.Parse("2006-01-02", firstN(str(spec.FirstRegistrationDate), len("2006-01-02"))); err == nil {
		sheet.FirstRegistration = t.Format(time.DateOnly)
	}
	return sheet, nil
}

func word[T ~string](raw json.RawMessage, words map[string]T) T {
	t, _ := text(raw)
	return words[t]
}

// positive reads a number above zero; 0 otherwise.
func positive(raw json.RawMessage) float64 {
	if n, ok := number(raw); ok && n > 0 {
		return n
	}
	return 0
}

// whole reads a whole number above zero; 0 otherwise.
func whole(raw json.RawMessage) int {
	if n := positive(raw); n == math.Trunc(n) && n < math.MaxInt32 {
		return int(n)
	}
	return 0
}

func firstN(s string, n int) string {
	if len(s) < n {
		return s
	}
	return s[:n]
}

// powertrain reads fuelType. The EX30 reports NONE, as if it had no fuel. A plug-in
// hybrid reports its fuels joined by a slash: PETROL/ELECTRIC, observed on V60s of 2021
// and 2027; assumption: any list of fuels holding ELECTRIC is one (DIESEL/ELECTRIC). Any
// other value is neither: recognizing a variant on it would only mislead.
func powertrain(fuelType string) core.Powertrain {
	if fuelType == "ELECTRIC" || fuelType == "NONE" {
		return core.Electric
	}
	if fuels := strings.Split(fuelType, "/"); len(fuels) > 1 && slices.Contains(fuels, "ELECTRIC") {
		return core.PlugInHybrid
	}
	return core.OtherPowertrain
}

// fuelKind is the one fuel of an engine in fuelType: none when it names none known, or two.
func fuelKind(fuelType string) (core.FuelKind, bool) {
	fuels := strings.Split(fuelType, "/")
	petrol, diesel := slices.Contains(fuels, "PETROL"), slices.Contains(fuels, "DIESEL")
	switch {
	case petrol == diesel:
		return "", false
	case diesel:
		return core.Diesel, true
	}
	return core.Petrol, true
}

// openings maps a door's, a lid's or a window's state (the Connected Vehicle API's
// documentation lists OPEN, CLOSED, AJAR and UNSPECIFIED: unknown, absent).
var openings = map[string]core.Opening{"OPEN": core.Open, "AJAR": core.Ajar, "CLOSED": core.Closed}

// opening reads one value, and keeps the latest of their timestamps in at: the
// response's.
func opening(v *cvValue, at *time.Time) core.Value[core.Opening] {
	if v == nil {
		return core.Value[core.Opening]{}
	}
	o := enum(v.Value, timestamp(v.Timestamp), openings)
	if o.OK && o.At.After(*at) {
		*at = o.At
	}
	return o
}

func normalizeDoors(raw []byte, s *core.Snapshot) error {
	var v struct {
		Data struct {
			CentralLock    *cvValue `json:"centralLock"`
			FrontLeftDoor  *cvValue `json:"frontLeftDoor"`
			FrontRightDoor *cvValue `json:"frontRightDoor"`
			RearLeftDoor   *cvValue `json:"rearLeftDoor"`
			RearRightDoor  *cvValue `json:"rearRightDoor"`
			Hood           *cvValue `json:"hood"`
			Tailgate       *cvValue `json:"tailgate"`
			TankLid        *cvValue `json:"tankLid"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err //nolint:wrapcheck // wrapped by Normalize
	}
	s.Covers = core.FieldDoors
	d := v.Data
	var at time.Time
	doors := core.Doors{
		FrontLeft: opening(d.FrontLeftDoor, &at), FrontRight: opening(d.FrontRightDoor, &at),
		RearLeft: opening(d.RearLeftDoor, &at), RearRight: opening(d.RearRightDoor, &at),
		Hood: opening(d.Hood, &at), Tailgate: opening(d.Tailgate, &at), TankLid: opening(d.TankLid, &at),
	}
	if l := d.CentralLock; l != nil {
		// LOCKED or UNLOCKED; UNSPECIFIED is unknown.
		if lock, ok := text(l.Value); ok && (lock == "LOCKED" || lock == "UNLOCKED") {
			doors.Locked = core.Some(lock == "LOCKED", timestamp(l.Timestamp))
			if doors.Locked.At.After(at) {
				at = doors.Locked.At
			}
		}
	}
	if doors != (core.Doors{}) {
		s.Doors = core.Some(doors, at)
	}
	return nil
}

func normalizeWindows(raw []byte, s *core.Snapshot) error {
	var v struct {
		Data struct {
			FrontLeftWindow  *cvValue `json:"frontLeftWindow"`
			FrontRightWindow *cvValue `json:"frontRightWindow"`
			RearLeftWindow   *cvValue `json:"rearLeftWindow"`
			RearRightWindow  *cvValue `json:"rearRightWindow"`
			Sunroof          *cvValue `json:"sunroof"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err //nolint:wrapcheck // wrapped by Normalize
	}
	s.Covers = core.FieldWindows
	d := v.Data
	var at time.Time
	w := core.Windows{
		FrontLeft: opening(d.FrontLeftWindow, &at), FrontRight: opening(d.FrontRightWindow, &at),
		RearLeft: opening(d.RearLeftWindow, &at), RearRight: opening(d.RearRightWindow, &at),
		Sunroof: opening(d.Sunroof, &at),
	}
	if w != (core.Windows{}) {
		s.Windows = core.Some(w, at)
	}
	return nil
}
